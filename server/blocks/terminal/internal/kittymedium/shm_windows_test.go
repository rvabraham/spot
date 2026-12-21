package kittymedium

import "testing"

func TestPOSIXSharedMemoryIsUnavailable(t *testing.T) {
	tx := transfer(t, "t=s,f=32,s=1,v=1", "/sample")
	if _, err := AppendImage(nil, tx, DefaultOptions()); ErrorMessage(err) != "ENOSYS: unsupported medium" {
		t.Fatalf("unexpected shared memory result: %v", err)
	}
}
