//go:build !darwin

package persist

func OpenState(dir, host, build string) (StateStore, error) {
	store, err := OpenFixtureStore(dir)
	if err != nil {
		return nil, err
	}
	return store, nil
}
