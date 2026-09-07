package postgres

import (
	"testing"

	"github.com/google/uuid"

	"avito-kitchen/internal/domain"
)

func TestCartTotal(t *testing.T) {
	tests := []struct {
		name  string
		items []domain.CartItem
		want  int64
	}{
		{
			name:  "пустая корзина",
			items: []domain.CartItem{},
			want:  0,
		},
		{
			name: "одна позиция",
			items: []domain.CartItem{
				{ID: uuid.New(), PriceMinor: 45900, Quantity: 2},
			},
			want: 91800,
		},
		{
			name: "несколько позиций",
			items: []domain.CartItem{
				{ID: uuid.New(), PriceMinor: 45900, Quantity: 1},
				{ID: uuid.New(), PriceMinor: 12000, Quantity: 3},
				{ID: uuid.New(), PriceMinor: 9900, Quantity: 1},
			},
			want: 91800,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CartTotal(tt.items); got != tt.want {
				t.Fatalf("CartTotal(%v) = %d, хочу %d", tt.items, got, tt.want)
			}
		})
	}
}
