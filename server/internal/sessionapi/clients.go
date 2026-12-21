package sessionapi

import "github.com/rvabraham/spot/server/internal/session"

func ListClients[T any](sess *session.Session, project func(session.ClientInfo) (T, bool)) []T {
	out := []T{}
	for info := range sess.Clients() {
		if client, ok := project(info); ok {
			out = append(out, client)
		}
	}
	return out
}
