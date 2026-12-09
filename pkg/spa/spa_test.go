package spa

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
)

type trackingFS struct {
	http.FileSystem
	open atomic.Int64
}

type trackingFile struct {
	http.File
	fs *trackingFS
}

func (f *trackingFile) Close() error {
	f.fs.open.Add(-1)
	return f.File.Close()
}

func (t *trackingFS) Open(name string) (http.File, error) {
	f, err := t.FileSystem.Open(name)
	if err != nil {
		return nil, err
	}
	t.open.Add(1)
	return &trackingFile{File: f, fs: t}, nil
}

func TestServeSPAFallbackClosesIndex(t *testing.T) {
	fsys := &trackingFS{FileSystem: http.FS(fstest.MapFS{
		"index.html":  {Data: []byte("<html>index</html>")},
		"app/main.js": {Data: []byte("console.log(1)")},
	})}

	h := ServeSPA(fsys, "index.html")

	for _, path := range []string{"/some/route", "/app/main.js", "/"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))

		assert.Equal(t, http.StatusOK, rec.Code, path)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/some/route", nil))
	assert.Contains(t, rec.Body.String(), "index")
	assert.Equal(t, "text/html; charset=utf-8", rec.Header().Get("Content-Type"))

	assert.Zero(t, fsys.open.Load(), "all opened files must be closed")
}
