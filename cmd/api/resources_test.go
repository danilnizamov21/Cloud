package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"cloud/internal/db"
	"cloud/internal/storage"
	"golang.org/x/crypto/bcrypt"
)

type familyAPI struct {
	t      *testing.T
	repo   db.Repository
	h      http.Handler
	dir    string
	tokens map[string]string
}

func testFamily(t *testing.T) *familyAPI {
	t.Helper()
	repo := uploadRepository(t)
	cfg := devConfig(t, defaultMaxUploadBytes)
	cfg.allowDevUserHeader = false
	dir := t.TempDir()
	store, err := storage.NewLocal(dir)
	if err != nil {
		t.Fatal(err)
	}
	a := &familyAPI{t, repo, newHandler(store, repo, cfg), dir, map[string]string{}}
	for _, id := range []string{"u-1", "u-2", "u-3"} {
		u, err := repo.GetUser(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		a.tokens[id], err = cfg.tokens.Issue(id, u.Role)
		if err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func (a *familyAPI) do(user string, r *http.Request, status int) string {
	a.t.Helper()
	r.Header.Set("Authorization", "Bearer "+a.tokens[user])
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, r)
	if w.Code != status {
		a.t.Fatalf("%s %s %s: got %d, want %d", user, r.Method, r.URL.Path, w.Code, status)
	}
	return w.Body.String()
}

func (a *familyAPI) call(user, method, path, body string, status int) string {
	a.t.Helper()
	req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(body))
	return a.do(user, req, status)
}

func (a *familyAPI) upload(user, id string, status int) string {
	a.t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	if err := form.WriteField("folder_id", id); err != nil {
		a.t.Fatal(err)
	}
	f, err := form.CreateFormFile("file", "sample.png")
	if err != nil {
		a.t.Fatal(err)
	}
	if _, err := f.Write([]byte("\x89PNG\r\n\x1a\n")); err != nil {
		a.t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		a.t.Fatal(err)
	}
	req := httptest.NewRequest("POST", uploadURL, &b)
	req.Header.Set("Content-Type", form.FormDataContentType())
	raw := a.do(user, req, status)
	if status != 201 {
		return ""
	}
	var res uploadResponse
	if err := json.Unmarshal([]byte(raw), &res); err != nil {
		a.t.Fatal(err)
	}
	return res.ID.String()
}

func (a *familyAPI) folder(payload string) db.Folder {
	a.t.Helper()
	var f db.Folder
	body := a.call("u-2", "POST", "folders", payload, 201)
	if err := json.Unmarshal([]byte(body), &f); err != nil {
		a.t.Fatal(err)
	}
	if f.ID == "" || f.OwnerID != "u-2" {
		a.t.Fatal("missing folder identity")
	}
	return f
}

func TestAdminCreatesUser(t *testing.T) {
	a := testFamily(t)
	const body = `{"email":"Member@example.test","display_name":"Member","role":"admin","password":"unique-password"}`
	a.call("u-2", "POST", "admin/users", body, 403)
	a.call("u-1", "POST", "admin/users", strings.Replace(body, "admin", "superuser", 1), 400)
	response := a.call("u-1", "POST", "admin/users", body, 201)
	a.call("u-1", "POST", "admin/users", strings.ToLower(body), 409)
	for _, data := range []string{response, a.call("u-1", "GET", "admin/users", "", 200)} {
		if strings.Contains(data, "password") || strings.Contains(data, "access_token") || strings.Contains(data, "$2") {
			t.Fatal("credentials exposed")
		}
	}
	u, err := a.repo.GetUserByEmail(t.Context(), "member@example.test")
	if err != nil || u.Role != "admin" || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("unique-password")) != nil {
		t.Fatal("invalid created account")
	}
}

func TestStrictMediaOwner(t *testing.T) {
	a := testFamily(t)
	id := a.upload("u-2", "", 201)
	path := "media/" + id
	for _, other := range []string{"u-1", "u-3"} {
		a.call(other, "DELETE", path, "", 403)
		a.call(other, "PATCH", path+"/visibility", `{"visibility":"all"}`, 403)
	}
	a.call("u-2", "DELETE", path, "", 204)
	for _, other := range []string{"u-1", "u-3"} {
		a.call(other, "POST", path+"/restore", "", 403)
		a.call(other, "GET", path+"?trash=1", "", 404)
	}
	a.call("u-2", "GET", path, "", 404)
	a.call("u-2", "GET", path+"?trash=1", "", 200)
	a.call("u-2", "POST", path+"/restore", "", 204)
	a.call("u-3", "GET", path, "", 200)
}

func TestFolderVisibilityAndTrash(t *testing.T) {
	a := testFamily(t)
	ctx := t.Context()
	parent := a.folder(`{"name":"Family","visibility":"all","allowed_user_ids":["missing"]}`)
	f := "folders/" + parent.ID
	a.call("u-1", "PATCH", f, `{"name":"oops"}`, 403)
	a.call("u-2", "PATCH", f, `{"name":" Photos "}`, 204)
	a.call("u-3", "DELETE", f, "", 403)
	a.call("u-2", "PATCH", f+"/visibility", `{"visibility":"restricted","allowed_user_ids":[" u-3 ","","u-3"]}`, 204)
	got, err := a.repo.GetFolder(ctx, parent.ID)
	if err != nil || got.Name != "Photos" || strings.Join(got.AllowedUserIDs, ",") != "u-3" {
		t.Fatalf("folder: %+v %v", got, err)
	}
	a.call("u-1", "POST", "folders", `{"name":"Other","parent_id":"`+parent.ID+`"}`, 404)
	a.upload("u-3", parent.ID, 403)
	a.upload("u-2", "missing", 404)
	if entries, err := os.ReadDir(a.dir); err != nil || len(entries) > 0 {
		t.Fatal("unauthorized upload left a file")
	}
	id := a.upload("u-2", parent.ID, 201)
	path := "media/" + id
	a.call("u-1", "GET", path, "", 404)
	a.call("u-3", "GET", path, "", 200)
	a.call("u-2", "PATCH", path+"/visibility", `{"visibility":"restricted","allowed_user_ids":[" u-1 ","u-1"," "]}`, 204)
	a.call("u-3", "GET", path, "", 404)
	a.call("u-1", "GET", path, "", 404)
	a.call("u-2", "PATCH", path+"/visibility", `{"visibility":"restricted","allowed_user_ids":["u-3","missing"]}`, 400)
	item, err := a.repo.GetMediaItem(ctx, id)
	if err != nil || strings.Join(item.AllowedUserIDs, ",") != "u-1" {
		t.Fatalf("permissions changed on failed update: %+v %v", item, err)
	}
	a.call("u-1", "GET", path, "", 404)
	a.call("u-2", "PATCH", path+"/visibility", `{"visibility":"restricted","allowed_user_ids":[]}`, 204)
	a.call("u-3", "GET", path, "", 200)
	a.call("u-1", "GET", path, "", 404)
	a.call("u-2", "PATCH", f+"/visibility", `{"visibility":"all","allowed_user_ids":["u-3"]}`, 204)
	a.call("u-3", "GET", path, "", 404)
	a.call("u-2", "PATCH", path+"/visibility", `{"visibility":"all"}`, 204)
	a.call("u-3", "GET", path, "", 200)
	child := a.folder(`{"name":"Trips","parent_id":"` + parent.ID + `"}`)
	nested := a.upload("u-2", child.ID, 201)
	independent := a.upload("u-2", child.ID, 201)
	a.call("u-2", "DELETE", "media/"+independent, "", 204)
	a.call("u-2", "DELETE", f, "", 204)
	a.call("u-1", "POST", f+"/restore", "", 404)
	a.call("u-2", "POST", "media/"+nested+"/restore", "", 409)
	a.upload("u-2", child.ID, 409)
	for _, uid := range []string{"u-1", "u-2", "u-3"} {
		if strings.Contains(a.call(uid, "GET", "folders", "", 200), child.ID) || strings.Contains(a.call(uid, "GET", "media", "", 200), nested) {
			t.Fatal("deleted subtree visible")
		}
		if strings.Contains(a.call(uid, "GET", "folders?trash=1", "", 200), child.ID) != (uid == "u-2") || strings.Contains(a.call(uid, "GET", "media?trash=1", "", 200), nested) != (uid == "u-2") {
			t.Fatal("trash access mismatch")
		}
		a.call(uid, "GET", "media/"+nested, "", 404)
	}
	a.call("u-2", "POST", f+"/restore", "", 204)
	a.call("u-3", "GET", "media/"+nested, "", 200)
	a.call("u-3", "GET", path, "", 200)
	a.call("u-2", "GET", "media/"+independent, "", 404)
	a.call("u-2", "GET", "media/"+independent+"?trash=1", "", 200)
}
