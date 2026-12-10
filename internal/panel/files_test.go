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
	p.module = "files"
	bindHost(t.Context(), p, b.transportSource(), nil)

	const path = "/config.ini"
	const version = "content-observed-at-read"
	read := httptest.NewRecorder()
	saved := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.callBinding(read, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`["panel","/config.ini"]`)), "FilesRead")
		p.callBinding(saved, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
			`["panel","/config.ini","bmV3",{"expect":{"version":"content-observed-at-read"},"backup":true}]`,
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

func TestFileSaveDistinguishesHostPolicyFromFilePermissions(t *testing.T) {
	for refusal, code := range map[string]string{
		"policy_denied":     "PANEL_POLICY_DENIED",
		"permission_denied": "FS_PERMISSION_DENIED",
	} {
		t.Run(refusal, func(t *testing.T) {
			b, peer := servePeer(t, bridgeVersion)
			t.Cleanup(func() { _ = peer.Close() })
			p := &panel{host: "Selected host", module: "files"}
			bindHost(t.Context(), p, b.transportSource(), nil)
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				w := httptest.NewRecorder()
				p.callBinding(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(
					`["panel","/config.ini","bmV3",{"expect":{"version":"observed"}}]`,
				)), "FilesSave")
				done <- w
			}()
			var req struct {
				Op string
				ID uint32
			}
			if err := json.NewDecoder(peer).Decode(&req); err != nil || req.Op != "file.write" {
				t.Fatalf("save request = %+v (%v)", req, err)
			}
			if err := json.NewEncoder(peer).Encode(map[string]any{
				"op": req.Op, "id": req.ID, "error": refusal,
			}); err != nil {
				t.Fatal(err)
			}
			reply := <-done
			if reply.Code == http.StatusOK || !strings.Contains(reply.Body.String(), `"code":"`+code+`"`) {
				t.Fatalf("save = %d %s, want %s", reply.Code, reply.Body, code)
			}
		})
	}
}

func TestFileListReturnsLinkDestinationsInOneFrame(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{host: "Selected host"}
	p.module = "files"
	bindHost(t.Context(), p, b.transportSource(), nil)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		p.callBinding(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`["panel","/dir"]`)), "FilesList")
		done <- w
	}()
	var req struct {
		Op string
		ID uint32
	}
	reader := json.NewDecoder(peer)
	if err := reader.Decode(&req); err != nil || req.Op != "file.list" {
		t.Fatalf("list request = %+v (%v)", req, err)
	}
	if err := json.NewEncoder(peer).Encode(map[string]any{
		"op": req.Op, "id": req.ID, "value": []map[string]any{
			{"path": "/dir/link", "mode": 0o120777, "uid": 0, "gid": 0, "size": 6, "modTime": 0, "linkTarget": "target", "targetIsDir": true},
			{"path": "/dir/broken", "mode": 0o120777, "uid": 0, "gid": 0, "size": 7, "modTime": 0, "linkTarget": "missing", "targetIsDir": false},
		},
	}); err != nil {
		t.Fatal(err)
	}
	extra := make(chan error, 1)
	go func() {
		extra <- reader.Decode(&req)
	}()
	select {
	case err := <-extra:
		t.Fatalf("list needed another frame: %+v (%v)", req, err)
	case reply := <-done:
		if reply.Code != http.StatusOK ||
			!strings.Contains(reply.Body.String(), `"dir":true,"target":"target"`) ||
			!strings.Contains(reply.Body.String(), `"dir":false,"target":"missing"`) {
			t.Fatalf("list = %d %s", reply.Code, reply.Body)
		}
	}
}

func TestFileRenameReportsDestinationCollisionAfterThePreflight(t *testing.T) {
	b, peer := servePeer(t, bridgeVersion)
	t.Cleanup(func() { _ = peer.Close() })
	p := &panel{host: "Selected host"}
	p.module = "files"
	bindHost(t.Context(), p, b.transportSource(), nil)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		w := httptest.NewRecorder()
		p.callBinding(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`["panel","/old","/new"]`)), "FilesRename")
		done <- w
	}()
	var req struct {
		Op string
		ID uint32
	}
	reader, writer := json.NewDecoder(peer), json.NewEncoder(peer)
	refuse := func(op, code string) {
		t.Helper()
		if err := reader.Decode(&req); err != nil || req.Op != op {
			t.Fatalf("want %s, got %+v (%v)", op, req, err)
		}
		if err := writer.Encode(map[string]any{"op": req.Op, "id": req.ID, "error": code}); err != nil {
			t.Fatal(err)
		}
	}
	refuse("file.lstat", "not_found")
	refuse("file.rename", "already_exists")
	if reply := <-done; !strings.Contains(reply.Body.String(), `"code":"FS_EXISTS"`) {
		t.Fatalf("rename = %d %s", reply.Code, reply.Body)
	}
}
