package api

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
)

// exportMeta carries optional metadata for a CSV export. It is sent in
// response headers so the CSV body stays a plain, backward-compatible table.
type exportMeta struct {
	Total     int
	Truncated bool
	Extra     map[string]string
}

// writeJSON encodes v before writing headers so an encoding failure becomes a
// clean 500 instead of a truncated 200 response. Write errors are logged.
func writeJSON(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		log.Printf("encode response: %v", err)
		status = http.StatusInternalServerError
		body = []byte(`{"error":"internal error"}`)
	}
	body = append(body, '\n')
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if _, err := w.Write(body); err != nil {
		log.Printf("write response: %v", err)
	}
}

// writeCSV renders and writes a CSV export, handling encode and response write
// errors. Callers should log a non-nil error; headers are only written after
// the CSV has been encoded successfully.
func writeCSV(w http.ResponseWriter, name string, header []string, rows [][]string) error {
	return writeCSVWithMeta(w, name, header, rows, nil)
}

func writeCSVWithMeta(w http.ResponseWriter, name string, header []string, rows [][]string, meta *exportMeta) error {
	var buf bytes.Buffer
	cw := csv.NewWriter(&buf)
	if err := cw.Write(header); err != nil {
		return fmt.Errorf("encode csv header %s: %w", name, err)
	}
	if err := cw.WriteAll(rows); err != nil {
		return fmt.Errorf("encode csv rows %s: %w", name, err)
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("encode csv %s: %w", name, err)
	}

	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.csv"`, sanitizeFilename(name)))
	h.Set("X-Export-Rows", strconv.Itoa(len(rows)))
	if meta != nil {
		if meta.Total > 0 {
			h.Set("X-Export-Total", strconv.Itoa(meta.Total))
			if meta.Truncated || meta.Total > len(rows) {
				h.Set("X-Export-Truncated", "true")
			} else {
				h.Set("X-Export-Truncated", "false")
			}
		} else if meta.Truncated {
			h.Set("X-Export-Truncated", "true")
		}
		for k, v := range meta.Extra {
			if k = sanitizeHeaderKey(k); k != "" {
				h.Set("X-Export-"+k, v)
			}
		}
	}
	if _, err := w.Write(buf.Bytes()); err != nil {
		return fmt.Errorf("write csv %s: %w", name, err)
	}
	return nil
}

func sanitizeFilename(name string) string {
	name = strings.Map(func(r rune) rune {
		switch r {
		case '"', '\r', '\n', '/', '\\':
			return '_'
		}
		if r < 0x20 {
			return -1
		}
		return r
	}, name)
	if name == "" {
		return "export"
	}
	return name
}

func sanitizeHeaderKey(k string) string {
	var b strings.Builder
	for _, r := range k {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
