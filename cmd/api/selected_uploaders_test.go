package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const mp4Data = "\x00\x00\x00\x14ftypmp42\x00\x00\x00\x00mp42video-data"

func folderUpload(t *testing.T, folder, name string, data []byte, fileFirst bool) *http.Request {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	field := func() {
		if err := form.WriteField("folder_id", folder); err != nil {
			t.Fatal(err)
		}
	}
	if !fileFirst {
		field()
	}
	part, err := form.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := part.Write(data); err != nil {
		t.Fatal(err)
	}
	if fileFirst {
		field()
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", uploadURL, &body)
	req.Header.Set("Content-Type", form.FormDataContentType())
	return req
}

func TestDirectoryAndSelectedUploads(t *testing.T) {
	a := testFamily(t)
	a.call("", "GET", "users", "", 401)
	var users []map[string]string
	if err := json.Unmarshal([]byte(a.call("u-3", "GET", "users", "", 200)), &users); err != nil || len(users) != 3 {
		t.Fatalf("directory: %v", err)
	}
	for _, u := range users {
		if len(u) != 2 || u["id"] == "" || u["display_name"] == "" {
			t.Fatalf("unexpected directory fields: %v", u)
		}
	}

	f := a.folder(`{"name":"Trip","upload_policy":"selected","upload_user_ids":[" u-3 ","u-3"," ",""]}`)
	path := "folders/" + f.ID
	if !slices.Equal(f.UploadUserIDs, []string{"u-3"}) {
		t.Fatalf("uploaders: %v", f.UploadUserIDs)
	}
	for _, other := range []string{"u-1", "u-3"} {
		a.call(other, "PATCH", path+"/upload-policy", `{"upload_policy":"members"}`, 403)
	}
	a.upload("u-1", f.ID, 403)
	a.do("u-1", folderUpload(t, f.ID, "video.mp4", []byte(mp4Data), true), 403)
	for _, policy := range []string{"selected", "members"} {
		if policy == "members" {
			a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"members"}`, 204)
		}
		a.do("u-3", folderUpload(t, f.ID, "clip.jpg", []byte(mp4Data), false), 415)
		a.do("u-3", folderUpload(t, f.ID, "fake.mp4", testPNG(t), true), 415)
		a.do("u-3", folderUpload(t, f.ID, "sample.gif", []byte("GIF89abc"), true), 415)
	}
	if entries, err := os.ReadDir(a.dir); err != nil || len(entries) != 0 {
		t.Fatal("rejected upload left a file")
	}
	a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"selected","upload_user_ids":["u-3"]}`, 204)
	first := a.upload("u-3", f.ID, 201)
	var uploaded uploadResponse
	body := a.do("u-3", folderUpload(t, f.ID, "movie.mp4", []byte(mp4Data), true), 201)
	if err := json.Unmarshal([]byte(body), &uploaded); err != nil || uploaded.ContentType != "video/mp4" {
		t.Fatalf("video: %v %s", err, body)
	}
	second := uploaded.ID.String()
	for _, actor := range []string{"u-2", "u-3", "u-1"} {
		one := a.page(actor, f.ID, "?limit=1")
		two := a.page(actor, f.ID, "?limit=1&offset=1")
		if len(one.Items) != 1 || !one.HasMore || len(two.Items) != 1 || two.HasMore ||
			one.Items[0].ID != second || one.Items[0].Type != "video" || one.Items[0].Author.ID != "u-3" ||
			two.Items[0].ID != first || two.Items[0].Type != "image" || two.Items[0].Author.DisplayName != "Dev 3" {
			t.Fatalf("wrong pages: %+v %+v", one, two)
		}
	}
	for _, other := range []string{"u-2", "u-1"} {
		a.call(other, "DELETE", "media/"+second, "", 403)
	}
	before := a.page("u-2", f.ID, "")
	a.call("u-2", "DELETE", path, "", 409)
	if !reflect.DeepEqual(before, a.page("u-2", f.ID, "")) {
		t.Fatal("folder changed on conflict")
	}
	a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"selected","upload_user_ids":[]}`, 204)
	a.upload("u-3", f.ID, 403)
	a.call("u-3", "GET", "media/"+second, "", 200)
	a.upload("u-2", f.ID, 201)
	a.call("u-3", "DELETE", "media/"+second, "", 204)
	for _, other := range []string{"u-2", "u-1"} {
		a.call(other, "POST", "media/"+second+"/restore", "", 403)
	}
	a.call("u-3", "POST", "media/"+second+"/restore", "", 204)
}

func TestSelectedVisibilityAndRollback(t *testing.T) {
	a := testFamily(t)
	parent := a.folder(`{"name":"Root","visibility":"restricted","allowed_user_ids":["u-3"]}`)
	base := `{"name":"Private","parent_id":"` + parent.ID + `","visibility":"restricted","upload_policy":"selected","upload_user_ids":`
	for _, id := range []string{"missing", "u-1"} {
		a.call("u-2", "POST", "folders", base+`["`+id+`"]}`, 400)
	}
	if fs, err := a.repo.ListFolders(t.Context(), false); err != nil || len(fs) != 1 {
		t.Fatalf("partial folder create: %+v %v", fs, err)
	}
	f := a.folder(base + `["u-3"]}`)
	if !slices.Equal(f.AllowedUserIDs, []string{"u-3"}) {
		t.Fatal("uploader missing from viewers")
	}
	path := "folders/" + f.ID
	a.call("u-1", "PATCH", path+"/upload-policy", `{"upload_policy":"owner"}`, 404)
	a.upload("u-1", f.ID, 404)
	for _, id := range []string{"missing", "u-1"} {
		a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"selected","upload_user_ids":["`+id+`"]}`, 400)
		if got, err := a.repo.GetFolder(t.Context(), f.ID); err != nil || !reflect.DeepEqual(got, f) {
			t.Fatalf("partial policy change: %+v %v", got, err)
		}
	}
	a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"owner"}`, 204)
	a.upload("u-3", f.ID, 403)
	a.call("u-2", "PATCH", path+"/visibility", `{"visibility":"restricted"}`, 204)
	a.upload("u-3", f.ID, 404)
	a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"selected","upload_user_ids":[" u-3 ","","u-3"]}`, 204)
	raw := a.call("u-3", "GET", path, "", 200)
	if !strings.Contains(raw, `"can_upload":true`) || strings.Contains(raw, `["u-3"]`) {
		t.Fatalf("folder response: %s", raw)
	}
	a.call("u-2", "PATCH", path+"/visibility", `{"visibility":"restricted"}`, 204)
	photo := a.upload("u-3", f.ID, 201)
	a.call("u-2", "PATCH", "folders/"+parent.ID+"/visibility", `{"visibility":"restricted"}`, 204)
	a.upload("u-3", f.ID, 404)
	a.call("u-3", "GET", "media/"+photo, "", 200)
}

func TestUploadRange(t *testing.T) {
	a := testFamily(t)
	f := a.folder(`{"name":"Family","upload_policy":"members"}`)
	var res uploadResponse
	body := a.do("u-3", folderUpload(t, f.ID, "clip.mp4", []byte(mp4Data), false), 201)
	if err := json.Unmarshal([]byte(body), &res); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("GET", "/api/v1/media/"+res.ID.String(), nil)
	req.Header.Set("Authorization", "Bearer "+a.tokens["u-2"])
	req.Header.Set("Range", "bytes=4-7")
	w := httptest.NewRecorder()
	a.h.ServeHTTP(w, req)
	if w.Code != 206 || w.Body.String() != "ftyp" || w.Header().Get("Content-Range") != "bytes 4-7/30" || w.Header().Get("Content-Type") != "video/mp4" {
		t.Fatalf("range: %d %q %v", w.Code, w.Body, w.Header())
	}
}
