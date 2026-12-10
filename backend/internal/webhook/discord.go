package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"time"
)

var discordClient = &http.Client{Timeout: 5 * time.Second}

type discordResponse struct {
	ID string `json:"id"`
}

// requestDiscord sends a JSON or multipart payload to Discord with a 5s timeout.
func requestDiscord(ctx context.Context, url, method string, body []byte, contentType string, wait bool) (*discordResponse, bool) {
	if wait {
		url += "?wait=true"
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", contentType)

	resp, err := discordClient.Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, false
	}
	if !wait {
		return &discordResponse{}, true
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, false
	}
	var out discordResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, false
	}
	return &out, true
}

// detectPayload encodes a Discord embed with an optional PNG map attachment.
func detectPayload(embed map[string]any, image []byte) ([]byte, string, error) {
	if len(image) == 0 {
		b, err := json.Marshal(map[string]any{"embeds": []any{embed}})
		return b, "application/json", err
	}

	embed["image"] = map[string]string{"url": "attachment://map.png"}
	payloadJSON, err := json.Marshal(map[string]any{"embeds": []any{embed}})
	if err != nil {
		return nil, "", err
	}

	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	if err := mw.WriteField("payload_json", string(payloadJSON)); err != nil {
		return nil, "", err
	}

	h := make(textproto.MIMEHeader)
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="files[0]"; filename="map.png"`))
	h.Set("Content-Type", "image/png")
	pw, err := mw.CreatePart(h)
	if err != nil {
		return nil, "", err
	}
	if _, err := pw.Write(image); err != nil {
		return nil, "", err
	}
	if err := mw.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), mw.FormDataContentType(), nil
}
