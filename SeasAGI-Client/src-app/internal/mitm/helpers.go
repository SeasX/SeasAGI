package mitm

import (
	"bufio"
	"io"
	"strings"
)

// newBufReader creates an 8KB-buffered bufio.Reader for reading HTTP requests from a TLS connection.
func newBufReader(conn io.Reader) *bufio.Reader {
	return bufio.NewReaderSize(conn, 8192)
}

// stringReader creates an io.Reader from a string, used to construct error response bodies.
func stringReader(s string) io.Reader {
	return strings.NewReader(s)
}
