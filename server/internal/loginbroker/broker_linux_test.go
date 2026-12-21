package loginbroker

import "testing"

func TestShadowLoginStatus(t *testing.T) {
	for _, tc := range []struct{ password, expiry, want string }{
		{"!", "", "locked"},
		{"*", "", "locked"},
		{"", "", "locked"},
		{"placeholder", "100", "expired"},
		{"placeholder", "101", ""},
	} {
		got, err := parseShadowLoginStatus("cedar:"+tc.password+":1:0:99999:7::"+tc.expiry+":\n", "cedar", 100)
		if err != nil || got != tc.want {
			t.Errorf("login status = %q, %v; want %q", got, err, tc.want)
		}
	}
}
