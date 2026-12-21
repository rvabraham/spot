//go:build !darwin

package persist

func OpenState(dir, host, build string) (StateStore, error) {
	return OpenFixtureStore(dir)
}
