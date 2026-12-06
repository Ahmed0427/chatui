package server

import (
	"slices"
	"sync"
)

// hub tracks who is online. It is the only state shared between
// connections.
type hub struct {
	mu     sync.RWMutex
	online map[int64]map[*client]struct{} // user id → that user's devices
}

func newHub() *hub {
	return &hub{online: make(map[int64]map[*client]struct{})}
}

// add registers c and reports whether it is the user's first device.
func (h *hub) add(c *client) (first bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	devices := h.online[c.userID]
	if devices == nil {
		devices = make(map[*client]struct{})
		h.online[c.userID] = devices
	}
	devices[c] = struct{}{}
	return len(devices) == 1
}

// remove unregisters c and reports whether it was the user's last device.
// Senders hold the read lock while sending, so once remove returns,
// nothing can still be sending to c and its out channel can be closed.
func (h *hub) remove(c *client) (last bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	devices := h.online[c.userID]
	delete(devices, c)
	if len(devices) > 0 {
		return false
	}
	delete(h.online, c.userID)
	return true
}

// sendTo sends frame to every device of the given users who are online.
func (h *hub) sendTo(userIDs []int64, frame []byte) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, id := range userIDs {
		for c := range h.online[id] {
			c.send(frame)
		}
	}
}

// sendAll sends frame to every online device except those of one user.
func (h *hub) sendAll(frame []byte, except int64) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for id, devices := range h.online {
		if id == except {
			continue
		}
		for c := range devices {
			c.send(frame)
		}
	}
}

// onlineNames returns the usernames of everyone online, sorted.
func (h *hub) onlineNames() []string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	names := make([]string, 0, len(h.online))
	for _, devices := range h.online {
		for c := range devices {
			names = append(names, c.username)
			break
		}
	}
	slices.Sort(names)
	return names
}
