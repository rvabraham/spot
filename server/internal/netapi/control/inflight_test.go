package control

import "testing"

func TestInflightRequests(t *testing.T) {
	r := inflightRequests{maxCount: 2, maxBytes: 10, wake: make(chan struct{}, 1)}
	if ok, over := r.reserve("first", 11, true); !ok || over {
		t.Fatal("single large request should be admitted")
	}
	if ok, over := r.reserve("second", 1, true); !ok || !over || r.hasRoom() {
		t.Fatal("two requests should trigger the byte limit")
	}
	if !r.StartWait("first") || !r.hasRoom() {
		t.Fatal("waiting request should not count against capacity")
	}
	select {
	case <-r.wake:
	default:
		t.Fatal("capacity waiter was not notified")
	}
	if ok, _ := r.reserve("first", 0, false); ok {
		t.Fatal("waiting request must retain its ID")
	}
	r.EndWait("first")
	r.holdResponse("first", 8)
	if d := r.details(); d["in_flight"] != 2 || d["in_flight_bytes"] != 9 {
		t.Fatal(d)
	}
	r.release("first")
	r.release("second")
	if !r.empty() {
		t.Fatal(r.details())
	}
}
