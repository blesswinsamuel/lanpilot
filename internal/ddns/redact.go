package ddns

import (
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
)

const maxResponseBytes = 1 << 20 // 1 MiB

// sanitizeURLError strips credentials and query parameters from *url.Error so tokens
// never leak into logs, SQLite history, or the Web UI.
func sanitizeURLError(err error) error {
	if err == nil {
		return nil
	}
	var uerr *url.Error
	if errors.As(err, &uerr) {
		safeURL := uerr.URL
		if parsed, parseErr := url.Parse(uerr.URL); parseErr == nil {
			parsed.User = nil
			parsed.RawQuery = ""
			parsed.Fragment = ""
			safeURL = parsed.String()
		} else if idx := strings.IndexAny(safeURL, "?#"); idx >= 0 {
			safeURL = safeURL[:idx]
		}
		return fmt.Errorf("%s %s: %w", uerr.Op, safeURL, uerr.Err)
	}
	return err
}

func readBodyLimited(r io.Reader, limit int64) ([]byte, error) {
	return io.ReadAll(io.LimitReader(r, limit))
}

func drainAndClose(body io.ReadCloser) {
	if body == nil {
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(body, 64<<10))
	_ = body.Close()
}
