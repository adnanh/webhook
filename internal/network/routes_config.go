package network

func transportPath(prefix, endpoint string) string {
	if prefix == "" {
		prefix = DefaultTransportPrefix
	}
	return prefix + endpoint
}
