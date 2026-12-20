package pg_test

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"
	"github.com/testcontainers/testcontainers-go/wait"

	bookingpg "github.com/nikolaysavelev/soldout/internal/booking/adapters/pg"
	"github.com/nikolaysavelev/soldout/internal/booking/api"
	"github.com/nikolaysavelev/soldout/internal/booking/app"
	catalogapi "github.com/nikolaysavelev/soldout/internal/catalog/api"
	"github.com/nikolaysavelev/soldout/internal/platform/db"
	queueapi "github.com/nikolaysavelev/soldout/internal/queue/api"
)

// Интеграционный тест: два (и более) конкурентных hold на одно место → ровно один успех (I1).
// Требует Docker; пропускается с -short.
func TestConcurrentHolds_ExactlyOneWins(t *testing.T) {
	if testing.Short() {
		t.Skip("интеграционный тест: нужен Docker (пропуск с -short)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	pgc, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("soldout"), tcpostgres.WithUsername("soldout"), tcpostgres.WithPassword("soldout"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(60*time.Second)),
	)
	if err != nil {
		t.Fatalf("postgres container: %v", err)
	}
	t.Cleanup(func() { _ = pgc.Terminate(context.Background()) })

	url, err := pgc.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, url, slog.Default()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := db.NewPool(ctx, url, db.PoolOptions{MaxConns: 50}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Seed(ctx, pool, 3000, nil); err != nil {
		t.Fatalf("seed: %v", err)
	}

	eventID := uuid.MustParse("10000000-0000-4000-8000-000000000001")
	venueID := uuid.MustParse("20000000-0000-4000-8000-000000000001")
	svc := app.New(bookingpg.New(pool), fakeCatalog{eventID: eventID, venueID: venueID}, fakeQueue{}, fakePayment{}, fakeTickets{},
		app.Options{HoldTTL: time.Minute, TicketPriceMinor: 100}, slog.Default())

	const workers = 20
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 1, UserID: uuid.New(), AdmissionToken: "ok"})
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	var ok, held int
	for err := range results {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, api.ErrSeatHeld):
			held++
		default:
			t.Errorf("неожиданная ошибка: %v", err)
		}
	}
	if ok != 1 || held != workers-1 {
		t.Fatalf("ожидался ровно один успех и %d конфликтов, получено ok=%d held=%d", workers-1, ok, held)
	}

	// Лимит 4: пятый hold того же пользователя на другое место → ErrHoldLimit.
	user := uuid.New()
	for seat := int64(10); seat < 14; seat++ {
		if _, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: seat, UserID: user, AdmissionToken: "ok"}); err != nil {
			t.Fatalf("hold %d: %v", seat, err)
		}
	}
	if _, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 14, UserID: user, AdmissionToken: "ok"}); !errors.Is(err, api.ErrHoldLimit) {
		t.Fatalf("пятый hold должен упереться в лимит, получено %v", err)
	}

	// Освобождаем один hold → лимит снова позволяет; полный цикл order → pay → sold, повтор pay идемпотентен.
	orders0, err := bookingpg.New(pool).ListUserOrders(ctx, user)
	if err != nil || len(orders0) != 0 {
		t.Fatalf("у пользователя не должно быть заказов: %v %d", err, len(orders0))
	}
	first, err := svc.SeatStates(ctx, eventID)
	if err != nil {
		t.Fatal(err)
	}
	if first[10] != api.SeatStateHeld {
		t.Fatalf("место 10 должно быть held: %v", first[10])
	}
	var holdID uuid.UUID
	// находим id hold на место 13 через прямой запрос
	if err := pool.QueryRow(ctx, "/* test */ SELECT id FROM holds WHERE seat_id = 13 AND status = 'active'").Scan(&holdID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ReleaseHold(ctx, holdID); err != nil {
		t.Fatalf("release: %v", err)
	}
	h, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 100, UserID: user, AdmissionToken: "ok"})
	if err != nil {
		t.Fatalf("hold после освобождения: %v", err)
	}
	order, created, err := svc.CreateOrder(ctx, api.CreateOrderInput{HoldIDs: []uuid.UUID{h.ID}, UserID: user, IdempotencyKey: "k-1"})
	if err != nil || !created || order.Status != api.OrderPending || order.AmountMinor != 100 {
		t.Fatalf("create order: %+v created=%v err=%v", order, created, err)
	}
	if again, created2, err := svc.CreateOrder(ctx, api.CreateOrderInput{HoldIDs: []uuid.UUID{h.ID}, UserID: user, IdempotencyKey: "k-1"}); err != nil || created2 || again.ID != order.ID {
		t.Fatalf("повтор с тем же Idempotency-Key должен вернуть тот же заказ: %+v created=%v err=%v", again, created2, err)
	}
	if _, _, err := svc.CreateOrder(ctx, api.CreateOrderInput{HoldIDs: []uuid.UUID{h.ID}, UserID: user, IdempotencyKey: "k-2"}); !errors.Is(err, api.ErrHoldAlreadyOrdered) {
		t.Fatalf("hold в двух заказах запрещён: %v", err)
	}
	paid, err := svc.PayOrder(ctx, api.PayOrderInput{OrderID: order.ID})
	if err != nil || paid.Status != api.OrderPaid {
		t.Fatalf("pay: %+v %v", paid, err)
	}
	if again, err := svc.PayOrder(ctx, api.PayOrderInput{OrderID: order.ID}); err != nil || again.Status != api.OrderPaid {
		t.Fatalf("повторный pay должен быть идемпотентен: %+v %v", again, err)
	}
	states, err := svc.SeatStates(ctx, eventID)
	if err != nil || states[100] != api.SeatStateSold {
		t.Fatalf("место 100 должно быть sold: %v %v", states[100], err)
	}
	if n, err := svc.SoldCount(ctx, eventID); err != nil || n != 1 {
		t.Fatalf("SoldCount = %d, %v; ожидалось 1", n, err)
	}
	if _, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 100, UserID: uuid.New(), AdmissionToken: "ok"}); !errors.Is(err, api.ErrSeatSold) {
		t.Fatalf("проданное место нельзя удержать: %v", err)
	}
	// Отсутствие токена допуска → ErrAdmissionRequired.
	if _, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 101, UserID: uuid.New()}); !errors.Is(err, api.ErrAdmissionRequired) {
		t.Fatalf("без токена ожидался ErrAdmissionRequired: %v", err)
	}
}

type fakeCatalog struct{ eventID, venueID uuid.UUID }

func (f fakeCatalog) GroupSeats(_ context.Context, _, sectorID uuid.UUID) ([]catalogapi.Seat, error) {
	return []catalogapi.Seat{{ID: 201, SectorID: sectorID, VenueID: f.venueID, RowNo: 1, SeatNo: 1}, {ID: 202, SectorID: sectorID, VenueID: f.venueID, RowNo: 1, SeatNo: 2}, {ID: 203, SectorID: sectorID, VenueID: f.venueID, RowNo: 1, SeatNo: 3}, {ID: 204, SectorID: sectorID, VenueID: f.venueID, RowNo: 1, SeatNo: 4}}, nil
}

func (f fakeCatalog) ListEvents(context.Context) ([]catalogapi.Event, error) { return nil, nil }
func (f fakeCatalog) GetEvent(_ context.Context, id uuid.UUID) (catalogapi.Event, error) {
	if id != f.eventID {
		return catalogapi.Event{}, catalogapi.ErrEventNotFound
	}
	return catalogapi.Event{ID: id, VenueID: f.venueID, SalesState: catalogapi.SalesOpen}, nil
}
func (f fakeCatalog) GetSeat(_ context.Context, seatID int64) (catalogapi.Seat, error) {
	return catalogapi.Seat{ID: seatID, VenueID: f.venueID}, nil
}
func (f fakeCatalog) SeatMap(context.Context, uuid.UUID) (catalogapi.SeatMap, error) {
	return catalogapi.SeatMap{}, nil
}
func (f fakeCatalog) SectorSeatMap(context.Context, uuid.UUID, uuid.UUID) (catalogapi.SectorSeatMapResult, error) {
	return catalogapi.SectorSeatMapResult{}, nil
}
func (f fakeCatalog) CreateEvent(context.Context, catalogapi.CreateEventInput) (catalogapi.Event, error) {
	return catalogapi.Event{}, nil
}
func (f fakeCatalog) OpenSales(context.Context, uuid.UUID) (catalogapi.Event, error) {
	return catalogapi.Event{}, nil
}

type fakeQueue struct{}

func (fakeQueue) Join(context.Context, uuid.UUID, uuid.UUID) (queueapi.Admission, error) {
	return queueapi.Admission{Token: "ok"}, nil
}
func (fakeQueue) Validate(_ context.Context, token string, _, _ uuid.UUID) error {
	if token != "ok" {
		return queueapi.ErrAdmissionInvalid
	}
	return nil
}

type fakePayment struct{}

func (fakePayment) Charge(context.Context, api.ChargeRequest) (api.ChargeResult, error) {
	return api.ChargeResult{Succeeded: true, PSPRef: "test"}, nil
}

type fakeTickets struct{}

func (fakeTickets) Issue(context.Context, api.IssueRequest) error { return nil }

func TestGroups_ConcurrentReplayAndAtomicity(t *testing.T) {
	if testing.Short() {
		t.Skip("нужен Docker")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	pgc, err := tcpostgres.Run(ctx, "postgres:17-alpine",
		tcpostgres.WithDatabase("soldout"), tcpostgres.WithUsername("soldout"), tcpostgres.WithPassword("soldout"),
		testcontainers.WithWaitStrategy(wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(60*time.Second)),
	)
	if err != nil {
		t.Fatalf("postgres container: %v", err)
	}
	t.Cleanup(func() { _ = pgc.Terminate(context.Background()) })

	url, err := pgc.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, url, slog.Default()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	pool, err := db.NewPool(ctx, url, db.PoolOptions{MaxConns: 50}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if err := db.Seed(ctx, pool, 3000, nil); err != nil {
		t.Fatalf("seed: %v", err)
	}

	eventID := uuid.MustParse("10000000-0000-4000-8000-000000000001")
	venueID := uuid.MustParse("20000000-0000-4000-8000-000000000001")
	svc := app.New(bookingpg.New(pool), fakeCatalog{eventID: eventID, venueID: venueID}, fakeQueue{}, fakePayment{}, fakeTickets{},
		app.Options{HoldTTL: time.Minute, TicketPriceMinor: 100}, slog.Default())

	sectorID := uuid.MustParse("30000000-0000-4000-8000-0000000003e9")
	input := api.CreateGroupInput{EventID: eventID, SectorID: sectorID, UserID: uuid.New(), Count: 4, IdempotencyKey: "group-test", AdmissionToken: "ok"}
	const workers = 12
	results := make(chan api.HoldGroup, workers)
	failures := make(chan error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			g, err := svc.CreateGroup(ctx, input)
			if err != nil {
				failures <- err
				return
			}
			results <- g
		}()
	}
	wg.Wait()
	close(results)
	close(failures)
	for err := range failures {
		t.Errorf("повтор: %v", err)
	}
	var first api.HoldGroup
	for group := range results {
		if first.ID == uuid.Nil {
			first = group
		}
		if group.ID != first.ID || len(group.Holds) != 4 {
			t.Fatalf("повтор создал другую группу: %+v", group)
		}
	}
	conflict := input
	conflict.Count = 2
	if _, err := svc.CreateGroup(ctx, conflict); !errors.Is(err, api.ErrIdempotencyConflict) {
		t.Fatalf("конфликт ключа: %v", err)
	}
	// Другой пользователь конкурирует с одиночным hold за тот же отрезок.
	for _, h := range first.Holds {
		if err := svc.ReleaseHold(ctx, h.ID); err != nil {
			t.Fatal(err)
		}
	}
	again, err := svc.CreateGroup(ctx, input)
	if err != nil || again.ID != first.ID || !again.Holds[0].ExpiresAt.Equal(first.Holds[0].ExpiresAt) {
		t.Fatalf("повтор после release изменил результат или TTL: %v, %+v", err, again)
	}
	var revived int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM holds WHERE status='active' AND seat_id BETWEEN 201 AND 204").Scan(&revived); err != nil {
		t.Fatal(err)
	}
	if revived != 0 {
		t.Fatalf("повтор восстановил освобождённые hold: %d", revived)
	}
	input.IdempotencyKey = "race-group"
	input.UserID = uuid.New()
	start := make(chan struct{})
	done := make(chan error, 2)
	go func() { <-start; _, err := svc.CreateGroup(ctx, input); done <- err }()
	go func() {
		<-start
		_, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 202, UserID: uuid.New(), AdmissionToken: "ok"})
		done <- err
	}()
	close(start)
	successes := 0
	for i := 0; i < 2; i++ {
		err := <-done
		if err == nil {
			successes++
		} else if !errors.Is(err, api.ErrSeatHeld) {
			t.Fatalf("гонка: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("успешных запросов: %d", successes)
	}
	var active int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM holds WHERE status='active' AND seat_id BETWEEN 201 AND 204").Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 && active != 4 {
		t.Fatalf("частичная группа: %d", active)
	}
	// Лимит распространяется и на одиночные hold после группы.
	if active == 4 {
		if _, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 205, UserID: input.UserID, AdmissionToken: "ok"}); !errors.Is(err, api.ErrHoldLimit) {
			t.Fatalf("лимит: %v", err)
		}
	}

	// Разные места, один пользователь: без общего lock оба запроса могли бы дать пять hold.
	if _, err := pool.Exec(ctx, "UPDATE holds SET status='released' WHERE status='active'"); err != nil {
		t.Fatal(err)
	}
	input.UserID = uuid.New()
	input.IdempotencyKey = "user-limit-group"
	start = make(chan struct{})
	done = make(chan error, 2)
	go func() { <-start; _, err := svc.CreateGroup(ctx, input); done <- err }()
	go func() {
		<-start
		_, err := svc.CreateHold(ctx, api.CreateHoldInput{EventID: eventID, SeatID: 205, UserID: input.UserID, AdmissionToken: "ok"})
		done <- err
	}()
	close(start)
	successes = 0
	for i := 0; i < 2; i++ {
		err := <-done
		if err == nil {
			successes++
		} else if !errors.Is(err, api.ErrHoldLimit) {
			t.Fatalf("конкурентный лимит: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("конкурентный лимит: успешных запросов %d", successes)
	}
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM holds WHERE user_id=$1 AND status='active'", input.UserID).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if active != 1 && active != 4 {
		t.Fatalf("лимит пользователя нарушен: %d", active)
	}
	// Разный порядок входных ID должен давать один порядок захвата блокировок.
	start = make(chan struct{})
	done = make(chan error, 2)
	for _, ids := range [][]int64{{201, 202, 203, 204}, {204, 203, 202, 201}} {
		go func(ids []int64) {
			<-start
			done <- bookingpg.New(pool).InTx(ctx, func(tx app.Tx) error {
				if err := tx.LockGroupSeats(ctx, eventID, ids); err != nil {
					return err
				}
				time.Sleep(5 * time.Millisecond)
				return nil
			})
		}(ids)
	}
	close(start)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("порядок групповых блокировок: %v", err)
		}
	}
}
