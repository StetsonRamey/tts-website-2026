package services

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestFixRequestClosed(t *testing.T) {
	t.Chdir(t.TempDir())
	os.MkdirAll("public/create-fix-request", 0o755)
	os.WriteFile("public/create-fix-request/index.html", []byte(`<div data-fix-closed>`), 0o644)
	w := httptest.NewRecorder()
	FixRequestHandler(&Config{}, nil, nil)(w, httptest.NewRequest(http.MethodPost, "/fix-request", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", w.Code)
	}
}
