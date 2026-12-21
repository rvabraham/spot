//go:build unix

package sshtunnel

func openShareDir(root string) (string, error) { return privateDir(root, "spot-share-") }
