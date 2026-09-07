package domain

import "testing"

// Правило: пользователь отменяет заказ, пока тот не готов и не отменён.
func TestCanUserCancel(t *testing.T) {
	tests := []struct {
		status OrderStatus
		want   bool
	}{
		{StatusNew, true},
		{StatusAccepted, true},
		{StatusCooking, true},
		{StatusReady, false},
		{StatusDelivered, false},
		{StatusCancelled, false},
		{OrderStatus("UNKNOWN"), false},
	}

	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			if got := CanUserCancel(tt.status); got != tt.want {
				t.Fatalf("CanUserCancel(%s) = %v, хочу %v", tt.status, got, tt.want)
			}
		})
	}
}
