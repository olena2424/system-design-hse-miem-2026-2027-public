package pg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/nikolaysavelev/soldout/internal/booking/api"
	"github.com/nikolaysavelev/soldout/internal/booking/domain"
	"github.com/nikolaysavelev/soldout/internal/platform/db"
)

// LockGroupSeats берёт те же advisory-lock, что одиночный hold, по возрастанию ID.
// ORDER BY использует ключ места: volatile-функция блокировки вычисляется после сортировки.
func (q *queries) LockGroupSeats(ctx context.Context, eventID uuid.UUID, seatIDs []int64) error {
	if len(seatIDs) < 1 || len(seatIDs) > api.MaxTicketsPerUser {
		return api.ErrValidation
	}
	_, err := q.db.Exec(ctx, `/* booking.lock_group_seats */
		SELECT pg_advisory_xact_lock(hashtext($1::text), chosen.seat_id::int)
		FROM unnest($2::bigint[]) AS chosen(seat_id)
		ORDER BY chosen.seat_id`, eventID, seatIDs)
	if err != nil {
		return fmt.Errorf("booking: блокировка мест группы: %w", err)
	}
	return nil
}

// InsertGroupHolds записывает группу одним запросом, сохраняя барьер уникальности мест.
func (q *queries) InsertGroupHolds(ctx context.Context, holds []domain.Hold) error {
	if len(holds) < 1 || len(holds) > api.MaxTicketsPerUser {
		return api.ErrValidation
	}
	first := holds[0]
	ids := make([]uuid.UUID, 0, len(holds))
	seats := make([]int64, 0, len(holds))
	for _, h := range holds {
		if h.EventID != first.EventID || h.UserID != first.UserID || h.Status != api.HoldActive || !h.CreatedAt.Equal(first.CreatedAt) || !h.ExpiresAt.Equal(first.ExpiresAt) {
			return api.ErrValidation
		}
		ids = append(ids, h.ID)
		seats = append(seats, h.SeatID)
	}
	_, err := q.db.Exec(ctx, `/* booking.insert_group_holds */
 INSERT INTO holds(id,event_id,seat_id,user_id,status,expires_at,created_at)
 SELECT h.id,$2,h.seat_id,$3,'active',$4,$5
 FROM unnest($1::uuid[],$6::bigint[]) AS h(id,seat_id)`, ids, first.EventID, first.UserID, first.ExpiresAt, first.CreatedAt, seats)
	if db.IsUniqueViolation(err, "") {
		return api.ErrSeatHeld
	}
	if err != nil {
		return fmt.Errorf("booking: запись hold группы: %w", err)
	}
	return nil
}

// LockUser сериализует одиночные и групповые удержания одного пользователя.
func (q *queries) LockUser(ctx context.Context, eventID, userID uuid.UUID) error {
	_, err := q.db.Exec(ctx, "/* booking.lock_user */ SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "user:"+eventID.String()+":"+userID.String())
	if err != nil {
		return fmt.Errorf("booking: блокировка пользователя: %w", err)
	}
	return nil
}

// LockGroupKey обеспечивает повтор конкурентного запроса без второго эффекта.
func (q *queries) LockGroupKey(ctx context.Context, key string) error {
	_, err := q.db.Exec(ctx, "/* booking.lock_group_key */ SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "group:"+key)
	if err != nil {
		return fmt.Errorf("booking: блокировка ключа: %w", err)
	}
	return nil
}
func (q *queries) FindGroup(ctx context.Context, key string) (api.HoldGroup, bool, error) {
	var group api.HoldGroup
	var payload []byte
	err := q.db.QueryRow(ctx, "/* booking.find_group */ SELECT payload FROM booking_groups WHERE idempotency_key=$1", key).Scan(&payload)
	if errors.Is(err, pgx.ErrNoRows) {
		return group, false, nil
	}
	if err != nil {
		return group, false, fmt.Errorf("booking: чтение группы: %w", err)
	}
	if err := json.Unmarshal(payload, &group); err != nil {
		return group, false, fmt.Errorf("booking: декодирование группы: %w", err)
	}
	return group, true, nil
}
func (q *queries) InsertGroup(ctx context.Context, key string, group api.HoldGroup) error {
	payload, err := json.Marshal(group)
	if err != nil {
		return fmt.Errorf("booking: кодирование группы: %w", err)
	}
	_, err = q.db.Exec(ctx, "/* booking.insert_group */ INSERT INTO booking_groups(id,idempotency_key,payload) VALUES($1,$2,$3::jsonb)", group.ID, key, payload)
	if err != nil {
		return fmt.Errorf("booking: запись группы: %w", err)
	}
	return nil
}
func (q *queries) TakenSeats(ctx context.Context, eventID uuid.UUID, ids []int64) (map[int64]bool, error) {
	rows, err := q.db.Query(ctx, "/* booking.group_taken */ SELECT seat_id FROM holds WHERE event_id=$1 AND seat_id=ANY($2) AND status IN ('active','confirmed')", eventID, ids)
	if err != nil {
		return nil, fmt.Errorf("booking: занятость сектора: %w", err)
	}
	defer rows.Close()
	result := make(map[int64]bool)
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("booking: чтение места: %w", err)
		}
		result[id] = true
	}
	return result, rows.Err()
}
