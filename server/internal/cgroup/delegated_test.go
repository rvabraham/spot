package cgroup

import "testing"

func TestDelegatedPaths(t *testing.T) {
	const mount = "/sys/fs/cgroup"
	for _, membership := range []string{"0::/user.slice/spot.service\n", "0::/user.slice/spot.service/server\n"} {
		root, leaf, err := delegatedPaths(mount, membership)
		if err != nil || root != mount+"/user.slice/spot.service" || leaf != root+"/server" {
			t.Fatalf("%q: root = %q, leaf = %q, error = %v", membership, root, leaf, err)
		}
	}
	for _, membership := range []string{"0::/\n", "0::/server\n", "0::/../other\n", "1:cpu:/legacy\n"} {
		if _, _, err := delegatedPaths(mount, membership); err == nil {
			t.Fatalf("accepted %q", membership)
		}
	}
}
