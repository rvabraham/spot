package server

import "time"

type retiredTokens map[[16]byte]time.Time

func (r retiredTokens) add(token [16]byte, now time.Time, grace time.Duration) {
	for key, expiration := range r {
		if !now.Before(expiration) {
			delete(r, key)
		}
	}
	r[token] = now.Add(grace)
}
