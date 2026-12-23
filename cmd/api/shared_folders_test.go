package main

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"os"
	"reflect"
	"strings"
	"testing"

	"cloud/internal/db"
)

type photoPage struct {
	Items   []db.FolderMedia `json:"items"`
	Limit   int              `json:"limit"`
	Offset  int              `json:"offset"`
	HasMore bool             `json:"has_more"`
}

func (a *familyAPI) page(user, folderID, query string) photoPage {
	a.t.Helper()
	body := a.call(user, "GET", "folders/"+folderID+"/media"+query, "", 200)
	var page photoPage
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		a.t.Fatal(err)
	}
	return page
}

func (a *familyAPI) sendPhoto(user, folder string, data []byte, status int) string {
	a.t.Helper()
	var b bytes.Buffer
	form := multipart.NewWriter(&b)
	if err := form.WriteField("folder_id", folder); err != nil {
		a.t.Fatal(err)
	}
	file, err := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="photo.png"`},
		"Content-Type":        {"image/jpeg"},
	})
	if err != nil {
		a.t.Fatal(err)
	}
	if _, err := file.Write(data); err != nil {
		a.t.Fatal(err)
	}
	if err := form.Close(); err != nil {
		a.t.Fatal(err)
	}
	req := httptest.NewRequest("POST", uploadURL, &b)
	req.Header.Set("Content-Type", form.FormDataContentType())
	body := a.do(user, req, status)
	if status != 201 {
		return ""
	}
	var result uploadResponse
	if err := json.Unmarshal([]byte(body), &result); err != nil {
		a.t.Fatal(err)
	}
	if result.ContentType != "image/png" {
		a.t.Fatalf("wrong content type %s", result.ContentType)
	}
	return result.ID.String()
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestSharedFolder(t *testing.T) {
	a := testFamily(t)
	f := a.folder(`{"name":"Summer","visibility":"restricted","allowed_user_ids":["u-3"],"upload_policy":"members"}`)
	path := "folders/" + f.ID
	pngData := testPNG(t)
	first := a.sendPhoto("u-2", f.ID, pngData, 201)
	second := a.sendPhoto("u-3", f.ID, pngData, 201)
	for _, actor := range []string{"u-2", "u-3"} {
		page := a.page(actor, f.ID, "")
		if len(page.Items) != 2 || page.Limit != 50 || page.HasMore {
			t.Fatalf("unexpected page: %+v", page)
		}
		for _, photo := range page.Items {
			owner := map[string]string{first: "u-2", second: "u-3"}[photo.ID]
			if owner == "" || photo.Author.ID != owner || photo.Author.DisplayName != "Dev "+owner[2:] {
				t.Fatalf("invalid author: %+v", photo)
			}
			if data := a.call(actor, "GET", "media/"+photo.ID, "", 200); data != string(pngData) {
				t.Fatal("file changed")
			}
		}
	}
	for _, url := range []string{path, path + "/media", "media/" + first, "media/" + second} {
		a.call("u-1", "GET", url, "", 404)
	}
	a.upload("u-1", f.ID, 404)
	a.call("u-1", "PATCH", path+"/upload-policy", `{"upload_policy":"owner"}`, 404)
	a.call("u-3", "PATCH", path+"/upload-policy", `{"upload_policy":"owner"}`, 403)
	a.call("u-3", "PATCH", path, `{"name":"test"}`, 403)
	a.call("u-3", "PATCH", path+"/visibility", `{"visibility":"all"}`, 403)
	a.call("u-3", "DELETE", path, "", 403)
	a.call("u-3", "POST", "folders", `{"name":"child","parent_id":"`+f.ID+`"}`, 403)
	for _, actor := range []string{"u-1", "u-2"} {
		a.call(actor, "DELETE", "media/"+second, "", 403)
	}
	a.call("u-2", "DELETE", path, "", 409)
	a.call("u-2", "PATCH", path+"/visibility", `{"visibility":"restricted","allowed_user_ids":[]}`, 204)
	a.upload("u-3", f.ID, 404)
	a.call("u-3", "GET", path+"/media", "", 404)
	a.call("u-3", "GET", "media/"+first, "", 404)
	a.call("u-3", "GET", "media/"+second, "", 200)
	body := a.call("u-3", "GET", "media", "", 200)
	if !strings.Contains(body, second) || strings.Contains(body, first) {
		t.Fatal("wrong gallery after revocation")
	}
	a.call("u-3", "DELETE", "media/"+second, "", 204)
	for _, actor := range []string{"u-1", "u-2"} {
		a.call(actor, "POST", "media/"+second+"/restore", "", 403)
	}
	a.call("u-3", "POST", "media/"+second+"/restore", "", 204)
	a.call("u-3", "GET", "media/"+second, "", 200)
}

func TestSharedUploadPolicyAndContent(t *testing.T) {
	a := testFamily(t)
	f := a.folder(`{"name":"Default"}`)
	if f.UploadPolicy != db.UploadOwner {
		t.Fatalf("policy = %q", f.UploadPolicy)
	}
	a.upload("u-3", f.ID, 403)
	a.call("u-2", "POST", "folders", `{"name":"test","upload_policy":"anyone"}`, 400)
	path := "folders/" + f.ID
	a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"bad"}`, 400)
	a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"members"}`, 204)
	var got db.Folder
	if err := json.Unmarshal([]byte(a.call("u-3", "GET", path, "", 200)), &got); err != nil || got.UploadPolicy != db.UploadMembers {
		t.Fatalf("policy not saved: %v", err)
	}
	for _, data := range [][]byte{[]byte("not an image"), make([]byte, 1024), []byte("\x00\x00\x00\x14ftypmp42\x00\x00\x00\x00mp42")} {
		for _, user := range []string{"u-2", "u-3"} {
			a.sendPhoto(user, f.ID, data, 415)
		}
	}
	if entries, err := os.ReadDir(a.dir); err != nil || len(entries) != 0 {
		t.Fatal("rejected file persisted")
	}
	a.sendPhoto("u-3", f.ID, testPNG(t), 201)
	a.call("u-2", "PATCH", path+"/upload-policy", `{"upload_policy":"owner"}`, 204)
	a.upload("u-3", f.ID, 403)
}

func TestSharedFolderAncestorsAndConflict(t *testing.T) {
	a := testFamily(t)
	root := a.folder(`{"name":"Root"}`)
	child := a.folder(`{"name":"Trip","parent_id":"` + root.ID + `","upload_policy":"members"}`)
	ownerPhoto := a.upload("u-2", root.ID, 201)
	other := a.sendPhoto("u-3", child.ID, testPNG(t), 201)
	a.call("u-3", "PATCH", "media/"+other+"/visibility", `{"visibility":"restricted","allowed_user_ids":["u-1"]}`, 204)
	a.call("u-1", "GET", "media/"+other, "", 200)
	a.call("u-2", "PATCH", "folders/"+root.ID+"/visibility", `{"visibility":"restricted","allowed_user_ids":[]}`, 204)
	a.call("u-1", "GET", "media/"+other, "", 404)
	a.call("u-1", "GET", "folders/"+child.ID, "", 404)
	a.call("u-1", "GET", "folders/"+child.ID+"/media", "", 404)
	a.upload("u-3", child.ID, 404)
	a.call("u-3", "GET", "media/"+other, "", 200)
	ctx := t.Context()
	beforeFolders, err := a.repo.ListFolders(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	beforeItems, err := a.repo.ListMedia(ctx, false)
	if err != nil {
		t.Fatal(err)
	}
	a.call("u-2", "DELETE", "folders/"+root.ID, "", 409)
	afterFolders, err := a.repo.ListFolders(ctx, false)
	if err != nil || !reflect.DeepEqual(beforeFolders, afterFolders) {
		t.Fatal("folders changed on conflict")
	}
	afterItems, err := a.repo.ListMedia(ctx, false)
	if err != nil || !reflect.DeepEqual(beforeItems, afterItems) {
		t.Fatal("media changed on conflict")
	}
	a.call("u-3", "DELETE", "media/"+other, "", 204)
	a.call("u-2", "DELETE", "folders/"+root.ID, "", 204)
	a.call("u-2", "GET", "media/"+ownerPhoto+"?trash=1", "", 200)
	a.call("u-3", "POST", "media/"+other+"/restore", "", 409)
	a.call("u-2", "POST", "folders/"+root.ID+"/restore", "", 204)
	a.call("u-3", "GET", "media/"+other+"?trash=1", "", 200)
}

func TestFolderMediaPagination(t *testing.T) {
	a := testFamily(t)
	f := a.folder(`{"name":"Photos","upload_policy":"members"}`)
	first := a.upload("u-2", f.ID, 201)
	second := a.upload("u-3", f.ID, 201)
	hidden := a.upload("u-2", f.ID, 201)
	a.call("u-2", "PATCH", "media/"+hidden+"/visibility", `{"visibility":"restricted"}`, 204)
	one := a.page("u-3", f.ID, "?limit=1")
	two := a.page("u-3", f.ID, "?limit=1&offset=1")
	if len(one.Items) != 1 || one.Items[0].ID != second || !one.HasMore || len(two.Items) != 1 || two.Items[0].ID != first || two.HasMore || two.Offset != 1 {
		t.Fatalf("incorrect pages: %+v %+v", one, two)
	}
	for _, query := range []string{"limit=0", "limit=101", "offset=-1", "offset=x"} {
		a.call("u-3", "GET", "folders/"+f.ID+"/media?"+query, "", 400)
	}
}
