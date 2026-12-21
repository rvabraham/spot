package buildversion

var version string

func Or(fallback string) string {
	if version != "" {
		return version
	}
	return fallback
}
