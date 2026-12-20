package domain

import (
	"github.com/nikolaysavelev/soldout/internal/booking/api"
	"sort"
)

// GroupSeat — неизменяемая геометрия места, полученная через API каталога.
type GroupSeat struct {
	ID          int64
	Row, Number int
}

// FindAdjacent выбирает первый свободный отрезок; входной срез не меняется.
func FindAdjacent(seats []GroupSeat, taken map[int64]bool, count int) ([]GroupSeat, error) {
	if count < 1 || count > api.MaxTicketsPerUser {
		return nil, api.ErrValidation
	}
	ordered := append([]GroupSeat(nil), seats...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Row != ordered[j].Row {
			return ordered[i].Row < ordered[j].Row
		}
		return ordered[i].Number < ordered[j].Number
	})
	start := 0
	for i, seat := range ordered {
		if taken[seat.ID] {
			start = i + 1
			continue
		}
		if i > start && (seat.Row != ordered[i-1].Row || seat.Number != ordered[i-1].Number+1) {
			start = i
		}
		if i-start+1 == count {
			return ordered[start : i+1], nil
		}
	}
	return nil, api.ErrSeatHeld
}
