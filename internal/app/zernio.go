package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
)

// Zernio publishes to Instagram through https://zernio.com (docs.zernio.com).
type Zernio struct {
	client               *http.Client
	base, key, accountID string
	platform             string // "instagram" or "youtube"
}

type ZernioError struct {
	StatusCode int
	Message    string
}

func (e *ZernioError) Error() string {
	return fmt.Sprintf("خطای زرنیو HTTP %d: %s", e.StatusCode, e.Message)
}

func (z *Zernio) do(ctx context.Context, method, path string, in, out any) error {
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, z.base+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+z.key)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := z.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	if res.StatusCode/100 != 2 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(raw))
		}
		return &ZernioError{StatusCode: res.StatusCode, Message: e.Error}
	}
	if out != nil {
		return json.Unmarshal(raw, out)
	}
	return nil
}

// Upload sends a local file to Zernio storage and returns its public URL.
func (z *Zernio) Upload(ctx context.Context, path, contentType string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	var p struct {
		UploadURL string `json:"uploadUrl"`
		PublicURL string `json:"publicUrl"`
	}
	err = z.do(ctx, http.MethodPost, "/media/presign", map[string]any{
		"filename": "clip.mp4", "contentType": contentType, "size": st.Size(),
	}, &p)
	if err != nil {
		return "", err
	}
	if p.UploadURL == "" || p.PublicURL == "" {
		return "", fmt.Errorf("پاسخ presign زرنیو ناقص است")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, p.UploadURL, f)
	if err != nil {
		return "", err
	}
	req.ContentLength = st.Size()
	req.Header.Set("Content-Type", contentType)
	res, err := z.client.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<10))
		return "", &ZernioError{StatusCode: res.StatusCode, Message: "آپلود فایل ناموفق بود: " + strings.TrimSpace(string(b))}
	}
	return p.PublicURL, nil
}

// PublishReel publishes a single video as an Instagram Reel or YouTube Short
// (the title is only used by YouTube) and returns its URL when already known.
func (z *Zernio) PublishReel(ctx context.Context, mediaURL, caption, title string) (string, error) {
	specific := map[string]any{"shareToFeed": true}
	if z.platform == "youtube" {
		specific = map[string]any{"title": title, "visibility": "public", "madeForKids": false}
	}
	var out struct {
		Post struct {
			Status    string `json:"status"`
			Platforms []struct {
				Status          string `json:"status"`
				PlatformPostURL string `json:"platformPostUrl"`
			} `json:"platforms"`
		} `json:"post"`
	}
	err := z.do(ctx, http.MethodPost, "/posts", map[string]any{
		"content":    caption,
		"mediaItems": []map[string]string{{"type": "video", "url": mediaURL}},
		"platforms": []map[string]any{{
			"platform":             z.platform,
			"accountId":            z.accountID,
			"platformSpecificData": specific,
		}},
		"publishNow": true,
	}, &out)
	if err != nil {
		return "", err
	}
	switch out.Post.Status {
	case "failed", "partial", "cancelled":
		return "", fmt.Errorf("انتشار در اینستاگرام ناموفق بود (وضعیت %s)", out.Post.Status)
	}
	if len(out.Post.Platforms) > 0 {
		return out.Post.Platforms[0].PlatformPostURL, nil
	}
	return "", nil
}

// PublishStory publishes the video as an Instagram Story (no caption; Instagram
// limits stories to 60 seconds and 100 MB).
func (z *Zernio) PublishStory(ctx context.Context, mediaURL string) error {
	var out struct {
		Post struct {
			Status string `json:"status"`
		} `json:"post"`
	}
	err := z.do(ctx, http.MethodPost, "/posts", map[string]any{
		"platforms": []map[string]any{{
			"platform":             "instagram",
			"accountId":            z.accountID,
			"customMedia":          []map[string]string{{"type": "video", "url": mediaURL}},
			"platformSpecificData": map[string]any{"contentType": "story"},
		}},
		"publishNow": true,
	}, &out)
	if err != nil {
		return err
	}
	switch out.Post.Status {
	case "failed", "partial", "cancelled":
		return fmt.Errorf("انتشار استوری ناموفق بود (وضعیت %s)", out.Post.Status)
	}
	return nil
}
