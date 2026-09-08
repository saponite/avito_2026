// Package platform — HTTP-клиент API платформы «Авито.Кухня»:
// регистрация (Internal API) и операции заведения (Merchant API).
package platform

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"time"
)

// Client обращается к платформе. Потокобезопасен: после SetAPIKey
// состояние не меняется.
type Client struct {
	baseURL string
	apiKey  string
	http    *http.Client
}

// NewClient собирает клиент; apiKey проставляется после регистрации.
func NewClient(baseURL string) *Client {
	return &Client{
		baseURL: baseURL,
		http:    &http.Client{Timeout: 10 * time.Second},
	}
}

// SetAPIKey активирует Merchant API (ключ приходит из регистрации).
func (c *Client) SetAPIKey(key string) {
	c.apiKey = key
}

// Registration — ответ POST /internal/v1/merchants/register.
type Registration struct {
	MerchantID string `json:"merchantId"`
	APIKey     string `json:"apiKey"`
	Name       string `json:"name"`
	Existed    bool   `json:"existed"`
}

// Register регистрирует заведение (идемпотентно по registrationToken).
func (c *Client) Register(
	name, registrationToken, internalToken, callbackURL string,
) (Registration, error) {
	body := map[string]any{
		"name":              name,
		"registrationToken": registrationToken,
	}
	if callbackURL != "" {
		body["callbackUrl"] = callbackURL
	}
	var reg Registration
	err := c.call(http.MethodPost, "/internal/v1/merchants/register",
		body, internalToken, &reg)
	return reg, err
}

// MenuItem — позиция меню в Merchant API.
type MenuItem struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Category    string  `json:"category"`
	PriceMinor  int64   `json:"priceMinor"`
	IsAvailable bool    `json:"isAvailable"`
	ArchivedAt  *string `json:"archivedAt"`
}

// MenuItemInput — тело POST /merchant/menu-items.
type MenuItemInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	PriceMinor  int64  `json:"priceMinor"`
}

// ListMenuItems возвращает меню заведения (включая архивированные).
func (c *Client) ListMenuItems() ([]MenuItem, error) {
	var items []MenuItem
	err := c.call(http.MethodGet, "/api/v1/merchant/menu-items", nil, "", &items)
	return items, err
}

// CreateMenuItem публикует позицию меню.
func (c *Client) CreateMenuItem(in MenuItemInput) (MenuItem, error) {
	var item MenuItem
	err := c.call(http.MethodPost, "/api/v1/merchant/menu-items", in, "", &item)
	return item, err
}

// OpenWithCallback открывает заведение и указывает адрес вебхуков.
func (c *Client) OpenWithCallback(callbackURL string) error {
	body := map[string]any{"isOpen": true}
	if callbackURL != "" {
		body["callbackUrl"] = callbackURL
	}
	return c.call(http.MethodPatch, "/api/v1/merchant/me", body, "", nil)
}

// Order — заказ в Merchant API (поля — под нужды демо-заведения).
type Order struct {
	ID           string      `json:"id"`
	Status       string      `json:"status"`
	Items        []OrderItem `json:"items"`
	TotalMinor   int64       `json:"totalMinor"`
	CancelReason *string     `json:"cancelReason"`
	UpdatedAt    string      `json:"updatedAt"`
}

// OrderItem — позиция заказа (снимок).
type OrderItem struct {
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

// ListOrders возвращает заказы заведения; status="" — все.
func (c *Client) ListOrders(status string) ([]Order, error) {
	path := "/api/v1/merchant/orders?limit=100"
	if status != "" {
		path += "&status=" + url.QueryEscape(status)
	}
	var orders []Order
	err := c.call(http.MethodGet, path, nil, "", &orders)
	return orders, err
}

// ChangeOrderStatus применяет переход статуса заказа.
func (c *Client) ChangeOrderStatus(orderID, status, cancelReason string) (Order, error) {
	body := map[string]any{"status": status}
	if cancelReason != "" {
		body["cancelReason"] = cancelReason
	}
	var order Order
	err := c.call(http.MethodPost, "/api/v1/merchant/orders/"+orderID+"/status", body, "", &order)
	return order, err
}

// call выполняет запрос к платформе: internalToken — для Internal API,
// apiKey (если задан) — для Merchant API. out != nil — декодировать ответ.
func (c *Client) call(method, path string, body any, internalToken string, out any) error {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("serialize body: %w", err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequest(method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	switch {
	case internalToken != "":
		req.Header.Set("X-Internal-Token", internalToken)
	case c.apiKey != "":
		req.Header.Set("X-Api-Key", c.apiKey)
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("call platform: %w", err)
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			// Тело не закрылось — соединение утечёт, но не уронит процесс.
			slog.Warn("merchant-demo: закрытие тела ответа", "error", err)
		}
	}()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return &APIError{Status: resp.StatusCode, Body: string(raw)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// APIError — неуспешный ответ платформы (код + тело для диагностики).
type APIError struct {
	Status int
	Body   string
}

func (e *APIError) Error() string {
	body := e.Body
	if len(body) > 200 {
		body = body[:200]
	}
	return fmt.Sprintf("platform API: HTTP %d: %s", e.Status, body)
}
