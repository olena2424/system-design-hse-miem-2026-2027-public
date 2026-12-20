package app

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/nikolaysavelev/soldout/internal/booking/api"
	"github.com/nikolaysavelev/soldout/internal/booking/domain"
	catalogapi "github.com/nikolaysavelev/soldout/internal/catalog/api"
	queueapi "github.com/nikolaysavelev/soldout/internal/queue/api"
)

// CreateGroup — поиск и запись всех hold в одной транзакции; конфликт откатывает группу.
func (s *Service) CreateGroup(ctx context.Context, in api.CreateGroupInput) (api.HoldGroup, error) {
	var result api.HoldGroup
	if in.EventID == uuid.Nil || in.SectorID == uuid.Nil || in.UserID == uuid.Nil || in.Count < 1 || in.Count > api.MaxTicketsPerUser || len(in.IdempotencyKey) == 0 || len(in.IdempotencyKey) > 128 {
		return result, api.ErrValidation
	}
	if err := s.queue.Validate(ctx, in.AdmissionToken, in.EventID, in.UserID); err != nil {
		if errors.Is(err, queueapi.ErrAdmissionInvalid) {
			return result, api.ErrAdmissionRequired
		}
		return result, err
	}
	event, err := s.catalog.GetEvent(ctx, in.EventID)
	if err != nil {
		return result, err
	}
	if event.SalesState != catalogapi.SalesOpen {
		return result, api.ErrSalesClosed
	}
	seats, err := s.catalog.GroupSeats(ctx, in.EventID, in.SectorID)
	if err != nil {
		return result, err
	}
	geometry := make([]domain.GroupSeat, 0, len(seats))
	ids := make([]int64, 0, len(seats))
	for _, seat := range seats {
		geometry = append(geometry, domain.GroupSeat{ID: seat.ID, Row: seat.RowNo, Number: seat.SeatNo})
		ids = append(ids, seat.ID)
	}
	created := false
	err = s.store.InTx(ctx, func(tx Tx) error {
		if err := tx.LockGroupKey(ctx, in.IdempotencyKey); err != nil {
			return err
		}
		old, found, err := tx.FindGroup(ctx, in.IdempotencyKey)
		if err != nil {
			return err
		}
		if found {
			if old.EventID != in.EventID || old.UserID != in.UserID || old.SectorID != in.SectorID || old.Count != in.Count {
				return api.ErrIdempotencyConflict
			}
			result = old
			return nil
		}
		if err := tx.LockUser(ctx, in.EventID, in.UserID); err != nil {
			return err
		}
		n, err := tx.CountUserHolds(ctx, in.EventID, in.UserID)
		if err != nil {
			return err
		}
		if n+in.Count > api.MaxTicketsPerUser {
			return api.ErrHoldLimit
		}
		taken, err := tx.TakenSeats(ctx, in.EventID, ids)
		if err != nil {
			return err
		}
		selected, err := domain.FindAdjacent(geometry, taken, in.Count)
		if err != nil {
			return err
		}
		// Порядок advisory-lock одинаков для всех групп, независимо от геометрии.
		lockIDs := make([]int64, 0, len(selected))
		for _, seat := range selected {
			lockIDs = append(lockIDs, seat.ID)
		}
		if err := tx.LockGroupSeats(ctx, in.EventID, lockIDs); err != nil {
			return err
		}
		result = api.HoldGroup{ID: uuid.New(), EventID: in.EventID, SectorID: in.SectorID, UserID: in.UserID, Count: in.Count, Holds: make([]api.Hold, 0, in.Count)}
		now := s.now()
		holds := make([]domain.Hold, 0, in.Count)
		for _, seat := range selected {
			h := domain.NewHold(in.EventID, seat.ID, in.UserID, now, s.opts.HoldTTL)
			holds = append(holds, h)
			result.Holds = append(result.Holds, h.ToAPI())
		}
		if err := tx.InsertGroupHolds(ctx, holds); err != nil {
			return err
		}
		if err := tx.InsertGroup(ctx, in.IdempotencyKey, result); err != nil {
			return err
		}
		created = true
		return nil
	})
	if err != nil {
		return api.HoldGroup{}, err
	}
	if created {
		for _, h := range result.Holds {
			s.publishSeat(ctx, h.EventID, h.SeatID, api.SeatStateHeld, h.ID)
		}
	}
	return result, nil
}
