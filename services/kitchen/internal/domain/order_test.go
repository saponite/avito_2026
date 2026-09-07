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

// Правило: заведение ведёт заказ по happy path; отказ — только до готовки.
func TestCanMerchantTransition(t *testing.T) {
	tests := []struct {
		from, to OrderStatus
		want     bool
	}{
		{StatusNew, StatusAccepted, true},
		{StatusNew, StatusCancelled, true},
		{StatusNew, StatusCooking, false},   // пропуск шага
		{StatusNew, StatusDelivered, false}, // «доставить» непринятый заказ
		{StatusAccepted, StatusCooking, true},
		{StatusAccepted, StatusCancelled, true},
		{StatusCooking, StatusReady, true},
		{StatusCooking, StatusCancelled, false}, // готовим — поздно отменять
		{StatusReady, StatusDelivered, true},
		{StatusReady, StatusCancelled, false},
		{StatusDelivered, StatusNew, false},
		{StatusCancelled, StatusAccepted, false},
		{StatusNew, StatusNew, false}, // в тот же статус не переходим
		{OrderStatus("UNKNOWN"), StatusAccepted, false},
	}

	for _, tt := range tests {
		name := string(tt.from) + "→" + string(tt.to)
		t.Run(name, func(t *testing.T) {
			if got := CanMerchantTransition(tt.from, tt.to); got != tt.want {
				t.Fatalf("CanMerchantTransition(%s) = %v, хочу %v", name, got, tt.want)
			}
		})
	}
}

func TestOrderStatusValid(t *testing.T) {
	for _, s := range []OrderStatus{
		StatusNew, StatusAccepted, StatusCooking,
		StatusReady, StatusDelivered, StatusCancelled,
	} {
		if !s.Valid() {
			t.Errorf("Valid(%s) = false, хочу true", s)
		}
	}
	for _, s := range []OrderStatus{"", "new", "UNKNOWN", "ACCEPTED "} {
		if s.Valid() {
			t.Errorf("Valid(%q) = true, хочу false", s)
		}
	}
}
