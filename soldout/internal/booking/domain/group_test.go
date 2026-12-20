package domain

import (
	"errors"
	"github.com/nikolaysavelev/soldout/internal/booking/api"
	"testing"
)

func TestFindAdjacent(t *testing.T) {
	seats := []GroupSeat{{4, 2, 1}, {3, 1, 4}, {2, 1, 2}, {1, 1, 1}, {5, 2, 2}}
	for _, tc := range []struct {
		name string
		n    int
		busy map[int64]bool
		want []int64
		err  error
	}{
		{"первый ряд", 2, nil, []int64{1, 2}, nil},
		{"пропуск занятого", 2, map[int64]bool{1: true}, []int64{4, 5}, nil},
		{"нельзя через разрыв или ряд", 3, nil, nil, api.ErrSeatHeld},
		{"ноль", 0, nil, nil, api.ErrValidation},
		{"выше лимита", 5, nil, nil, api.ErrValidation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := FindAdjacent(seats, tc.busy, tc.n)
			if !errors.Is(err, tc.err) {
				t.Fatalf("ошибка: %v", err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("места: %v", got)
			}
			for i := range got {
				if got[i].ID != tc.want[i] {
					t.Fatalf("места: %v", got)
				}
			}
		})
	}
	if seats[0].ID != 4 {
		t.Fatal("вход изменён")
	}
}
