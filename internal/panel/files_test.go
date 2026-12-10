package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFileEditorPreservesHostVersion(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{host: "Selected host"}
	mountFiles(p, b.transportSource())

	const path = "/config.ini"
	const version = "content-observed-at-read"
	read := httptest.NewRecorder()
	saved := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.callBinding(read, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`["/config.ini"]`)), "FilesRead")
		p.callBinding(saved, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
			`[{"path":"/config.ini","version":"content-observed-at-read","data":"bmV3","backup":true}]`,
		)), "FilesSave")
	}()

	var request struct {
		Op   string
		ID   uint32
		Args map[string]any
	}
	reader := json.NewDecoder(peer)
	writer := json.NewEncoder(peer)
	if err := reader.Decode(&request); err != nil {
		t.Fatal(err)
	}
	if request.Op != "file.read" || request.Args["path"] != path {
		t.Fatalf("read request = %+v", request)
	}
	if err := writer.Encode(map[string]any{
		"op": request.Op, "id": request.ID,
		"value": map[string]any{"file": fileMetadata{Path: path, Bytes: 3, RawMode: 0o100600}, "version": version, "data": []byte("old")},
	}); err != nil {
		t.Fatal(err)
	}
	request.Args = nil
	if err := reader.Decode(&request); err != nil {
		t.Fatal(err)
	}
	if request.Op != "file.write" || request.Args["path"] != path ||
		request.Args["expect"] != version || request.Args["data"] != "bmV3" ||
		request.Args["backup"] != true || len(request.Args) != 4 {
		t.Fatalf("save request = %+v", request)
	}
	if err := writer.Encode(map[string]any{"op": request.Op, "id": request.ID, "error": "version_conflict"}); err != nil {
		t.Fatal(err)
	}
	<-done
	if read.Code != http.StatusOK || !strings.Contains(read.Body.String(), `"version":"`+version+`"`) {
		t.Fatalf("read = %d %s", read.Code, read.Body.String())
	}
	if saved.Code == http.StatusOK || !strings.Contains(saved.Body.String(), `"code":"FS_CHANGED"`) {
		t.Fatalf("save = %d %s", saved.Code, saved.Body.String())
	}
}
