package web

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"math/rand"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var imageAvatarRe = regexp.MustCompile(`^image:[0-9a-f]{16}\.png$`)

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 90, 255})
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// putImage uploads body as the multipart field "image".
func (e *env) putImage(t *testing.T, id int64, body []byte) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("image", "a.png")
	fw.Write(body)
	mw.Close()
	req, _ := http.NewRequest("PUT", e.ts.URL+"/api/projects/"+itoa(id)+"/avatar", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-HobStack", "1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, raw
}

func (e *env) avatarOf(t *testing.T, id int64) string {
	t.Helper()
	p, err := e.st.GetProject(id)
	if err != nil {
		t.Fatal(err)
	}
	return p.Avatar
}

func TestAvatarImage(t *testing.T) {
	e := setup(t)
	p := e.createProject(t, t.TempDir())
	code, raw := e.putImage(t, p.ID, pngBytes(t, 300, 200))
	if code != 200 {
		t.Fatalf("PUT: %d %s", code, raw)
	}
	var out struct{ Avatar string }
	json.Unmarshal(raw, &out)
	if !imageAvatarRe.MatchString(out.Avatar) || e.avatarOf(t, p.ID) != out.Avatar {
		t.Fatalf("avatar = %q", out.Avatar)
	}
	name := strings.TrimPrefix(out.Avatar, "image:")
	res, err := http.Get(e.ts.URL + "/api/projects/" + itoa(p.ID) + "/avatar/" + name)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" ||
		res.Header.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(res.Header.Get("Cache-Control"), "immutable") {
		t.Fatalf("GET: %d %v", res.StatusCode, res.Header)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(body))
	if err != nil || cfg.Width != 300 || cfg.Height != 200 {
		t.Fatalf("served image: %v %v", cfg, err)
	}
	// another file name: 404
	if code, _ := e.do(t, "GET", "/api/projects/"+itoa(p.ID)+"/avatar/0000000000000000.png", nil); code != 404 {
		t.Fatalf("other name: %d", code)
	}
	// the project JSON carries it
	if _, raw := e.do(t, "GET", "/api/projects/"+itoa(p.ID), nil); !strings.Contains(string(raw), `"avatar":"`+out.Avatar+`"`) {
		t.Fatalf("project JSON: %s", raw)
	}
}

func TestAvatarRejectsBadImages(t *testing.T) {
	e := setup(t)
	p := e.createProject(t, t.TempDir())
	if code, raw := e.putImage(t, p.ID, pngBytes(t, 20, 20)); code != 200 {
		t.Fatalf("PUT: %d %s", code, raw)
	}
	before := e.avatarOf(t, p.ID)

	var jb bytes.Buffer
	jpeg.Encode(&jb, image.NewRGBA(image.Rect(0, 0, 10, 10)), nil)
	// a PNG over 512 KB: noisy pixels do not compress
	rng := rand.New(rand.NewSource(1))
	big := image.NewNRGBA(image.Rect(0, 0, 600, 600))
	for i := range big.Pix {
		big.Pix[i] = uint8(rng.Intn(256))
	}
	var bb bytes.Buffer
	png.Encode(&bb, big)
	if bb.Len() <= 512<<10 {
		t.Fatalf("test PNG too small: %d", bb.Len())
	}
	// ~540 KB: over the file limit but under the request cap, so the handler's own size check answers
	mid := image.NewNRGBA(image.Rect(0, 0, 370, 370))
	for i := range mid.Pix {
		mid.Pix[i] = uint8(rng.Intn(256))
	}
	var mb bytes.Buffer
	png.Encode(&mb, mid)
	if mb.Len() <= 512<<10 || mb.Len() > 512<<10+avatarFormExtra {
		t.Fatalf("mid PNG size %d is not between the file limit and the request cap", mb.Len())
	}
	cases := map[string][]byte{
		"just over size": mb.Bytes(),
		"jpeg":      jb.Bytes(),
		"over size": bb.Bytes(),
		"too wide":  pngBytes(t, 1025, 10),
		"truncated": pngBytes(t, 200, 200)[:100],
	}
	for name, body := range cases {
		if code, raw := e.putImage(t, p.ID, body); code != 400 {
			t.Errorf("%s: %d %s", name, code, raw)
		}
		if got := e.avatarOf(t, p.ID); got != before {
			t.Errorf("%s changed the avatar to %q", name, got)
		}
	}
}

func TestAvatarEmoji(t *testing.T) {
	e := setup(t)
	p := e.createProject(t, t.TempDir())
	path := "/api/projects/" + itoa(p.ID) + "/avatar"
	for emoji, want := range map[string]string{"🦊": "emoji:🦊", "👩‍💻": "emoji:👩‍💻"} {
		code, raw := e.do(t, "PUT", path, map[string]string{"emoji": emoji})
		if code != 200 || !strings.Contains(string(raw), `"avatar":"`+want+`"`) || e.avatarOf(t, p.ID) != want {
			t.Fatalf("%q: %d %s", emoji, code, raw)
		}
	}
	// 9 x 4 = 36 bytes; 17 x 2 = 34 bytes
	for _, bad := range []string{"a", "1️⃣", "", strings.Repeat("🦊", 9), strings.Repeat("é", 17)} {
		if code, raw := e.do(t, "PUT", path, map[string]string{"emoji": bad}); code != 400 {
			t.Errorf("%q: %d %s", bad, code, raw)
		}
	}
	// exactly 32 bytes passes
	if code, raw := e.do(t, "PUT", path, map[string]string{"emoji": strings.Repeat("🦊", 8)}); code != 200 {
		t.Errorf("32 bytes: %d %s", code, raw)
	}
}

func TestAvatarReplaceAndDelete(t *testing.T) {
	e := setup(t)
	p := e.createProject(t, t.TempDir())
	dir := filepath.Join(e.dirs.Projects, strconv.FormatInt(p.ID, 10), "avatar")
	e.putImage(t, p.ID, pngBytes(t, 30, 30))
	first := strings.TrimPrefix(e.avatarOf(t, p.ID), "image:")
	e.putImage(t, p.ID, pngBytes(t, 40, 40))
	second := strings.TrimPrefix(e.avatarOf(t, p.ID), "image:")
	files, _ := os.ReadDir(dir)
	if first == second || len(files) != 1 || files[0].Name() != second {
		t.Fatalf("only the current file stays: %v", files)
	}
	if code, _ := e.do(t, "GET", "/api/projects/"+itoa(p.ID)+"/avatar/"+first, nil); code != 404 {
		t.Fatalf("old name: %d", code)
	}
	// emoji empties the folder
	if code, _ := e.do(t, "PUT", "/api/projects/"+itoa(p.ID)+"/avatar", map[string]string{"emoji": "🦊"}); code != 200 {
		t.Fatal("emoji")
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Fatalf("files left: %v", files)
	}
	if code, _ := e.do(t, "GET", "/api/projects/"+itoa(p.ID)+"/avatar/"+second, nil); code != 404 {
		t.Fatalf("image after emoji: %d", code)
	}
	if code, _ := e.do(t, "DELETE", "/api/projects/"+itoa(p.ID)+"/avatar", nil); code != 204 || e.avatarOf(t, p.ID) != "" {
		t.Fatalf("DELETE: %d %q", code, e.avatarOf(t, p.ID))
	}
}

func TestAvatarUnknownProject(t *testing.T) {
	e := setup(t)
	if code, _ := e.do(t, "PUT", "/api/projects/999/avatar", map[string]string{"emoji": "🦊"}); code != 404 {
		t.Errorf("PUT emoji: %d", code)
	}
	if code, _ := e.putImage(t, 999, pngBytes(t, 10, 10)); code != 404 {
		t.Errorf("PUT image: %d", code)
	}
	if code, _ := e.do(t, "DELETE", "/api/projects/999/avatar", nil); code != 404 {
		t.Errorf("DELETE: %d", code)
	}
	if code, _ := e.do(t, "GET", "/api/projects/999/avatar/0123456789abcdef.png", nil); code != 404 {
		t.Errorf("GET: %d", code)
	}
}

func TestAvatarRemovedWithProject(t *testing.T) {
	e := setup(t)
	p := e.createProject(t, t.TempDir())
	e.putImage(t, p.ID, pngBytes(t, 30, 30))
	dir := filepath.Join(e.dirs.Projects, strconv.FormatInt(p.ID, 10))
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	if code, raw := e.do(t, "DELETE", "/api/projects/"+itoa(p.ID), nil); code != 204 {
		t.Fatalf("DELETE project: %d %s", code, raw)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("project folder still there: %v", err)
	}
}
