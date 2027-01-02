package profile

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	profilespec "github.com/vetchium/src/typespec/hub/profile"

	"backend/internal/apiserver"
	hubruntime "backend/internal/hub"
	"backend/internal/profilepicture"
)

type uploadPictureStoreStub struct {
	putCount int
}

func (s *uploadPictureStoreStub) Put(
	context.Context, pgtype.UUID, profilepicture.Sanitized,
) error {
	s.putCount++
	return nil
}

func TestPictureUploadRejectsOversizeBeforeDecoding(t *testing.T) {
	store := &uploadPictureStoreStub{}
	server := &hubruntime.Server{
		Runtime:  apiserver.New(nil, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Pictures: store,
	}
	for _, unknownLength := range []bool{false, true} {
		request := httptest.NewRequest(http.MethodPost, "/api/hub/profile/picture/upload",
			bytes.NewReader(make([]byte, profilespec.MaxPictureBytes+1)))
		request.Header.Set("Content-Type", "image/jpeg")
		request.Header.Set("Idempotency-Key", "picture-test-key-123456")
		if unknownLength {
			request.ContentLength = -1
		}
		response := httptest.NewRecorder()
		UploadPicture(server)(response, request)
		if response.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("unknown length=%t: status=%d body=%s",
				unknownLength, response.Code, response.Body.String())
		}
	}
	if store.putCount != 0 {
		t.Fatal("oversized request reached object storage")
	}
}

func TestPictureUploadRejectsDisguisedContentBeforeDatabase(t *testing.T) {
	store := &uploadPictureStoreStub{}
	server := &hubruntime.Server{
		Runtime:  apiserver.New(nil, slog.New(slog.NewTextHandler(io.Discard, nil))),
		Pictures: store,
	}
	request := httptest.NewRequest(http.MethodPost, "/api/hub/profile/picture/upload",
		bytes.NewReader([]byte("not a JPEG")))
	request.Header.Set("Content-Type", "image/jpeg")
	request.Header.Set("Idempotency-Key", "picture-test-key-123456")
	response := httptest.NewRecorder()
	UploadPicture(server)(response, request)
	if response.Code != http.StatusBadRequest || store.putCount != 0 {
		t.Fatalf("invalid image status=%d puts=%d", response.Code, store.putCount)
	}
}
