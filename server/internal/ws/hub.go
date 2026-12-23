package ws

import (
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
)

type Message struct {
	Type    string `json:"type"`
	Payload any    `json:"payload"`
}

type Client struct {
	ID   string
	Conn *websocket.Conn
	Role string
	send chan []byte
	mu   sync.Mutex
}

func (c *Client) WriteJSON(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case c.send <- b:
		return nil
	default:
		return nil // 慢客户端丢弃，避免阻塞
	}
}

func (c *Client) writePump() {
	ticker := time.NewTicker(25 * time.Second)
	defer ticker.Stop()
	defer c.Conn.Close()
	for {
		select {
		case msg, ok := <-c.send:
			if !ok {
				return
			}
			_ = c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.Conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.Conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.Conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

type Hub struct {
	mu      sync.RWMutex
	clients map[*Client]bool
	seq     atomic.Uint64
}

func NewHub() *Hub {
	return &Hub{clients: map[*Client]bool{}}
}

func (h *Hub) Add(c *Client) {
	h.mu.Lock()
	h.clients[c] = true
	h.mu.Unlock()
	go c.writePump()
}

func (h *Hub) Remove(c *Client) {
	h.mu.Lock()
	delete(h.clients, c)
	h.mu.Unlock()
	close(c.send)
}

func (h *Hub) Broadcast(msg Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		_ = c.WriteJSON(msg)
	}
}

func (h *Hub) SendToRole(role string, msg Message) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for c := range h.clients {
		if c.Role == role {
			_ = c.WriteJSON(msg)
		}
	}
}

func (h *Hub) SendToClient(c *Client, msg Message) {
	if c != nil {
		_ = c.WriteJSON(msg)
	}
}

// RoleClients 按连接顺序返回指定角色的客户端列表
func (h *Hub) RoleClients(role string) []*Client {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := []*Client{}
	for c := range h.clients {
		if c.Role == role {
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := strconv.ParseUint(out[i].ID, 10, 64)
		b, _ := strconv.ParseUint(out[j].ID, 10, 64)
		return a < b
	})
	return out
}

func (h *Hub) Count(role string) int {
	h.mu.RLock()
	defer h.mu.RUnlock()
	n := 0
	for c := range h.clients {
		if role == "" || c.Role == role {
			n++
		}
	}
	return n
}

var Upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin:     func(r *http.Request) bool { return true },
}

// ServeWS 建立 WebSocket 连接，role 由查询参数 tv / mobile 指定
func (h *Hub) ServeWS(
	onConnect func(role string, c *Client),
	onMessage func(role string, c *Client, data []byte),
	onDisconnect func(role string, c *Client),
) gin.HandlerFunc {
	return func(c *gin.Context) {
		role := c.Query("role")
		if role != "tv" && role != "mobile" {
			role = "mobile"
		}
		conn, err := Upgrader.Upgrade(c.Writer, c.Request, nil)
		if err != nil {
			return
		}
		client := &Client{
			ID:   strconv.FormatUint(h.seq.Add(1), 10),
			Conn: conn,
			Role: role,
			send: make(chan []byte, 64),
		}
		h.Add(client)
		if onConnect != nil {
			onConnect(role, client)
		}
		defer func() {
			h.Remove(client)
			if onDisconnect != nil {
				onDisconnect(role, client)
			}
		}()
		for {
			_, data, err := conn.ReadMessage()
			if err != nil {
				return
			}
			if onMessage != nil {
				onMessage(role, client, data)
			}
		}
	}
}
