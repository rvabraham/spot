package terminal

import (
	"cmp"
	"encoding/json"
	"fmt"
	"hash/maphash"
	"slices"
	"time"
)

func SortedProcesses(ports []ListeningPort, describe func(int) ProcessInfo) []ProcessInfo {
	included := make(map[int]bool)
	out := make([]ProcessInfo, 0)
	for _, port := range ports {
		if !included[port.PID] {
			out = append(out, describe(port.PID))
			included[port.PID] = true
		}
	}
	slices.SortFunc(out, func(a, b ProcessInfo) int { return cmp.Compare(a.PID, b.PID) })
	return out
}

type PortsStatus string

func (s PortsStatus) Normalize() PortsStatus {
	switch s {
	case "ok", "partial", "unsupported":
		return s
	default:
		return "partial"
	}
}

type PortOwner = ProcessInfo

type ListeningPort struct {
	Port      int       `json:"port"`
	Address   string    `json:"address"`
	Protocol  string    `json:"protocol"`
	PID       int       `json:"pid,omitempty"`
	FirstSeen time.Time `json:"first_seen_at"`
}

type PortsResp struct {
	Status    PortsStatus     `json:"status"`
	Ports     []ListeningPort `json:"ports"`
	Processes []PortOwner     `json:"processes"`
	Truncated bool            `json:"truncated,omitempty"`
	ID        uint64          `json:"id,omitempty"`
}

func (p PortsResp) Complete() bool { return p.Status == "ok" && !p.Truncated }

func (p PortsResp) WithTimestamps(previous PortsResp, now time.Time) PortsResp {
	type listener struct {
		port, pid         int
		address, protocol string
	}
	seen := make(map[listener]time.Time, len(previous.Ports))
	for _, port := range previous.Ports {
		seen[listener{port.Port, port.PID, port.Address, port.Protocol}] = port.FirstSeen
	}
	now = now.UTC().Truncate(time.Second)
	for i, port := range p.Ports {
		port.FirstSeen = now
		if at, ok := seen[listener{port.Port, port.PID, port.Address, port.Protocol}]; ok {
			port.FirstSeen = at
		}
		p.Ports[i] = port
	}
	return p
}

func (p PortsResp) ShouldSend(previous PortsResp) bool {
	var sent portsSent
	if previous.Status != "" {
		sent = portsSent{valid: true, hadPorts: len(previous.Ports) > 0, hash: previous.eventHash()}
	}
	return sent.shouldSend(p)
}

type portsSent struct {
	valid    bool
	hash     uint64
	hadPorts bool
}

var portsHashSeed = maphash.MakeSeed()

func (p PortsResp) eventHash() uint64 {
	return maphash.Bytes(portsHashSeed, mustMarshal(p))
}

func (s *portsSent) shouldSend(p PortsResp) bool {
	if (!s.valid && len(p.Ports) == 0) || (!s.hadPorts && p.Status == "unsupported") {
		return false
	}
	hash := p.eventHash()
	if s.valid && hash == s.hash {
		return false
	}
	*s = portsSent{valid: true, hash: hash, hadPorts: len(p.Ports) > 0}
	return true
}

func mustMarshal(p PortsResp) []byte {
	b, err := json.Marshal(p)
	if err != nil {
		panic(err)
	}
	return b
}

func (p PortsResp) LimitReply(limit int, results *Results) (PortsResp, error) {
	data, err := json.Marshal(p)
	if err != nil || len(data) <= limit {
		return p, err
	}
	p.Truncated = true
	p.ID, err = results.putPorts(string(data), time.Now())
	if err != nil {
		return PortsResp{}, err
	}
	empty := p
	empty.Ports, empty.Processes = []ListeningPort{}, []PortOwner{}
	encoded, err := json.Marshal(empty)
	if err != nil {
		return PortsResp{}, err
	}
	if len(encoded) > limit {
		return PortsResp{}, fmt.Errorf("too_large: terminal ports exceed the reply limit")
	}
	return p.fitPorts(limit - len(encoded))
}

func sizedPortBytes(port ListeningPort) (int, error) {
	data, err := json.Marshal(port)
	return len(data), err
}

func (p PortsResp) fitPorts(budget int) (PortsResp, error) {
	ownerSizes := make(map[int]int, len(p.Processes))
	for _, owner := range p.Processes {
		data, err := json.Marshal(owner)
		if err != nil {
			return PortsResp{}, err
		}
		ownerSizes[owner.PID] += len(data) + 1
	}
	pids := make(map[int]bool, len(p.Processes))
	hasOwners := false
	n := 0
	for _, port := range p.Ports {
		cost, err := sizedPortBytes(port)
		if err != nil {
			return PortsResp{}, err
		}
		if n > 0 {
			cost++
		}
		ownerSize := ownerSizes[port.PID]
		if !pids[port.PID] && ownerSize != 0 {
			cost += ownerSize
			if !hasOwners {
				cost--
			}
		}
		if cost > budget {
			break
		}
		budget -= cost
		n++
		pids[port.PID] = true
		hasOwners = hasOwners || ownerSize != 0
	}
	p.Ports = p.Ports[:n]
	if p.Ports == nil {
		p.Ports = []ListeningPort{}
	}
	p.Processes = slices.DeleteFunc(append([]PortOwner{}, p.Processes...), func(process PortOwner) bool { return !pids[process.PID] })
	return p, nil
}

func (r *Results) storePorts(data string, now time.Time) uint64 {
	id, _ := r.putPorts(data, now)
	return id
}

func (r *Results) putPorts(data string, now time.Time) (uint64, error) {
	if r.spool != nil && r.ports.id != 0 && r.ports.data == data {
		if _, err := r.spool.ReadChunk(r.ports.id, 0, 0); err == nil {
			return r.ports.id, nil
		}
	}
	id, err := r.store("ports", data, now)
	if err == nil {
		r.ports = storedPorts{id: id, data: data}
	}
	return id, err
}

type storedPorts struct {
	id   uint64
	data string
}
