package file

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Scanner checks a file for viruses. infected is true with the signature's name when a
// virus is found; err means the scan could not be done at all.
type Scanner interface {
	Scan(ctx context.Context, r io.Reader) (infected bool, signature string, err error)
}

// ClamAV talks to a clamd daemon over TCP (the INSTREAM command), so the file need not be
// on the daemon's disk. Addr is host:port, usually port 3310.
type ClamAV struct {
	Addr    string
	Timeout time.Duration
}

const clamChunk = 64 * 1024

func (c *ClamAV) Scan(ctx context.Context, r io.Reader) (bool, string, error) {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	d := net.Dialer{Timeout: 5 * time.Second}
	conn, err := d.DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return false, "", fmt.Errorf("clamav: %w", err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(timeout))

	if _, err := conn.Write([]byte("zINSTREAM\x00")); err != nil {
		return false, "", fmt.Errorf("clamav: %w", err)
	}
	buf := make([]byte, clamChunk)
	size := make([]byte, 4)
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(size, uint32(n))
			if _, err := conn.Write(size); err != nil {
				return false, "", fmt.Errorf("clamav: %w", err)
			}
			if _, err := conn.Write(buf[:n]); err != nil {
				return false, "", fmt.Errorf("clamav: %w", err)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return false, "", rerr
		}
	}
	if _, err := conn.Write([]byte{0, 0, 0, 0}); err != nil {
		return false, "", fmt.Errorf("clamav: %w", err)
	}
	reply, err := io.ReadAll(io.LimitReader(conn, 4096))
	if err != nil {
		return false, "", fmt.Errorf("clamav: %w", err)
	}
	answer := strings.TrimSpace(string(bytes.TrimRight(reply, "\x00")))
	// "stream: OK" | "stream: <signature> FOUND" | "INSTREAM size limit exceeded. ERROR"
	switch {
	case strings.HasSuffix(answer, " OK"):
		return false, "", nil
	case strings.HasSuffix(answer, " FOUND"):
		sig := strings.TrimSuffix(strings.TrimPrefix(answer, "stream: "), " FOUND")
		return true, sig, nil
	default:
		return false, "", errors.New("clamav: " + answer)
	}
}
