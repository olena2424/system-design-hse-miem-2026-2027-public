package app

import (
	"context"
	"github.com/google/uuid"
	"github.com/nikolaysavelev/soldout/internal/catalog/api"
)

// GroupSeats отдаёт только геометрию: проекция занятости не участвует в бронировании.
func (s *Service) GroupSeats(ctx context.Context, eventID, sectorID uuid.UUID) ([]api.Seat, error) {
	event, err := s.repo.GetEvent(ctx, eventID)
	if err != nil {
		return nil, err
	}
	sector, err := s.repo.GetSector(ctx, sectorID)
	if err != nil {
		return nil, err
	}
	if sector.VenueID != event.VenueID || sector.Kind != api.SectorSeated {
		return nil, api.ErrValidation
	}
	seats, err := s.sectorSeats(ctx, sectorID)
	if err != nil {
		return nil, err
	}
	result := make([]api.Seat, 0, len(seats))
	for _, seat := range seats {
		result = append(result, seat.ToAPI())
	}
	return result, nil
}
