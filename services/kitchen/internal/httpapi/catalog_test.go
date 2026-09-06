package httpapi

import (
	"reflect"
	"testing"

	"github.com/google/uuid"

	"avito-kitchen/internal/domain"
)

func item(category, name string) domain.MenuItem {
	return domain.MenuItem{
		ID:         uuid.New(),
		Name:       name,
		Category:   category,
		PriceMinor: 100,
	}
}

func TestGroupMenu(t *testing.T) {
	// Запрос из БД приходит отсортированным по (category, name).
	input := []domain.MenuItem{
		item("Десерты", "Чизкейк"),
		item("Десерты", "Тирамису"),
		item("Пицца", "Маргарита"),
		item("Пицца", "Пепперони"),
		item("Пицца", "Четыре сыра"),
	}

	got := groupMenu(input)

	want := []domain.MenuCategory{
		{Category: "Десерты", Items: input[0:2]},
		{Category: "Пицца", Items: input[2:5]},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("groupMenu: получено %#v, ожидалось %#v", got, want)
	}

	// Категория с одной позицией не должна отбрасываться.
	if len(got) != 2 || len(got[0].Items) != 2 || len(got[1].Items) != 3 {
		t.Fatalf("groupMenu: некорректные длины групп: %#v", got)
	}
}

func TestGroupMenuEmpty(t *testing.T) {
	// Пустое меню → пустой список категорий (не nil: клиент ждёт []).
	got := groupMenu(nil)
	if got == nil || len(got) != 0 {
		t.Fatalf("groupMenu(nil): ожидался пустой не-nil срез, получено %#v", got)
	}
}

func TestGroupMenuSingleCategory(t *testing.T) {
	input := []domain.MenuItem{item("Пицца", "Маргарита")}
	got := groupMenu(input)
	if len(got) != 1 || got[0].Category != "Пицца" || len(got[0].Items) != 1 {
		t.Fatalf("groupMenu: некорректная группировка одного элемента: %#v", got)
	}
}
