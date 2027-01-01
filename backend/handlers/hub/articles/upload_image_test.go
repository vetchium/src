package articles

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	articlesspec "github.com/vetchium/src/typespec/hub/articles"

	"backend/internal/apiserver"
	hubruntime "backend/internal/hub"
)

func pngImage(t *testing.T, width, height int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, image.NewGray(image.Rect(0, 0, width, height))); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// animatedPNG adds an APNG control chunk after the header of a still PNG.
func animatedPNG(t *testing.T) []byte {
	t.Helper()
	still := pngImage(t, 16, 16)
	data := append([]byte("acTL"), make([]byte, 8)...)
	chunk := binary.BigEndian.AppendUint32(nil, 8)
	chunk = append(chunk, data...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(data))
	// The signature and the IHDR chunk are 33 bytes.
	return append(append(append([]byte{}, still[:33]...), chunk...), still[33:]...)
}

// A refused upload answers before any database or object-store work: the
// server here has neither.
func TestUploadImageRefusesBadImages(t *testing.T) {
	store := &imageStoreStub{}
	server := &hubruntime.Server{
		Runtime:       apiserver.New(nil, slog.New(slog.NewTextHandler(io.Discard, nil))),
		ArticleImages: store,
	}
	oversize := make([]byte, articlesspec.MaxImageBytes+1)
	for name, tc := range map[string]struct {
		contentType   string
		body          []byte
		unknownLength bool
		status        int
	}{
		"oversize":                   {"image/jpeg", oversize, false, 413},
		"oversize of unknown size":   {"image/jpeg", oversize, true, 413},
		"other type":                 {"image/gif", []byte("GIF89a"), false, 422},
		"disguised bytes":            {"image/jpeg", []byte("not a JPEG"), false, 422},
		"PNG declared as JPEG":       {"image/jpeg", pngImage(t, 16, 16), false, 422},
		"animated PNG":               {"image/png", animatedPNG(t), false, 422},
		"side below 16 pixels":       {"image/png", pngImage(t, 15, 16), false, 422},
		"side above 7,680 pixels":    {"image/png", pngImage(t, 7681, 16), false, 422},
		"more than 33,177,600 px":    {"image/png", pngImage(t, 7680, 4321), false, 422},
		"empty body of a known type": {"image/png", nil, false, 422},
	} {
		request := httptest.NewRequest(http.MethodPost,
			"/api/hub/articles/upload-image", bytes.NewReader(tc.body))
		request.Header.Set("Content-Type", tc.contentType)
		request.Header.Set("Idempotency-Key", "article-image-key-123456")
		if tc.unknownLength {
			request.ContentLength = -1
		}
		response := httptest.NewRecorder()
		UploadImage(server)(response, request)
		if response.Code != tc.status {
			t.Errorf("%s: status=%d body=%s", name, response.Code, response.Body)
		}
	}
	if store.puts != 0 {
		t.Fatal("a refused upload reached object storage")
	}
}
