package lateget

// В этой модели оба источника передают полный снимок одного заказа.
// Version назначает сервер при изменении заказа. Чем она больше, тем новее данные.
type Snapshot struct {
	Status  string `json:"status"`
	Version int    `json:"version"`
}

// TODO 3. Найди ошибку. Повтор старой или той же версии не меняет current.
// Статусы могут быть произвольными. Время получения не определяет свежесть.
func apply(current, incoming Snapshot) Snapshot {
	if incoming.Version > current.Version {
		return incoming
	}

	return current
}
