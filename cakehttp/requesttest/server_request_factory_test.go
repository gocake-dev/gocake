package requesttest

import (
	"errors"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

func resetAppConfig(t *testing.T) {
	t.Helper()
	prev := core.AppConfig().Read("App")
	_ = core.AppConfig().Delete("App")
	t.Cleanup(func() {
		_ = core.AppConfig().Delete("App")
		if prev != nil {
			_ = core.AppConfig().Write("App", prev)
		}
	})
}

// Ports: Http/ServerRequestFactoryTest::testFromGlobalsSuperGlobals, Http/ServerRequestFactoryTest::testFromGlobalsUriScheme, Http/ServerRequestFactoryTest::testFromGlobalsUrlSession, Http/ServerRequestFactoryTest::testFromGlobalsUrlBaseDefined, Http/ServerRequestFactoryTest::testFromGlobalsUrlEncoded, Http/ServerRequestFactoryTest::testCreateServerRequest
func TestServerRequestFactoryGlobalsAndCreate(t *testing.T) {
	resetAppConfig(t)

	// testFromGlobalsSuperGlobals
	post := map[string]any{"title": "custom"}
	files := map[string]any{
		"image": map[string]any{
			"tmp_name": "factories_test.go",
			"error":    0,
			"name":     "cats.png",
			"type":     "image/png",
			"size":     2112,
		},
	}
	res, err := cakehttp.ServerRequestFromGlobals(nil, map[string]any{"query": "string"}, post, map[string]string{"key": "value"}, files)
	if err != nil {
		t.Fatalf("ServerRequestFromGlobals: %v", err)
	}
	if res.GetCookie("key") != "value" || res.GetQuery("query") != "string" {
		t.Fatalf("cookie/query mismatch")
	}
	if res.Data("title") != "custom" || len(res.UploadedFiles()) != 1 {
		t.Fatalf("body/files mismatch")
	}
	uf, ok := res.Data("image").(*cakehttp.UploadedFile)
	if !ok || uf.Size() != 2112 || uf.Error() != 0 || uf.ClientFilename() != "cats.png" || uf.ClientMediaType() != "image/png" {
		t.Fatalf("uploaded file mismatch: %#v", res.Data("image"))
	}

	// testFromGlobalsUriScheme
	req, err := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT":          "/cake/repo/webroot",
		"PHP_SELF":               "/index.php",
		"REQUEST_URI":            "/posts/add",
		"HTTP_X_FORWARDED_PROTO": "https",
		"REMOTE_ADDR":            "8.8.8.8",
	}, nil, nil, nil, nil)
	if err != nil {
		t.Fatalf("UriScheme: %v", err)
	}
	if req.Scheme() != "http" || req.URI().Scheme != "http" {
		t.Fatalf("untrusted scheme: %q %q", req.Scheme(), req.URI().Scheme)
	}
	req = req.WithTrustedProxies([]string{"8.8.8.8"})
	if req.Scheme() != "https" || req.URI().Scheme != "https" {
		t.Fatalf("trusted scheme: %q %q", req.Scheme(), req.URI().Scheme)
	}

	// testFromGlobalsUrlSession
	_ = core.AppConfig().Write("App.base", "/basedir")
	reqSess, err := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/cake/repo/webroot",
		"PHP_SELF":      "/index.php",
		"REQUEST_URI":   "/posts/add",
	}, nil, nil, nil, nil)
	if err != nil || reqSess.Session() == nil {
		t.Fatalf("UrlSession: %v", err)
	}
	if reqSess.GetAttribute("webroot") != "/basedir/" {
		t.Fatalf("webroot = %v", reqSess.GetAttribute("webroot"))
	}

	// testFromGlobalsUrlBaseDefined
	_ = core.AppConfig().Write("App.base", "basedir")
	reqBase, err := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/cake/repo/webroot",
		"PHP_SELF":      "/index.php",
		"REQUEST_URI":   "/posts/add",
	}, nil, nil, nil, nil)
	if err != nil || reqBase.GetAttribute("base") != "basedir" || reqBase.GetAttribute("webroot") != "basedir/" || reqBase.Path() != "/posts/add" {
		t.Fatalf("UrlBaseDefined failed: base=%v webroot=%v path=%q err=%v", reqBase.GetAttribute("base"), reqBase.GetAttribute("webroot"), reqBase.Path(), err)
	}
	_ = core.AppConfig().Delete("App")

	// testFromGlobalsUrlEncoded
	reqEnc, err := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/cake/repo/branches/webroot",
		"PHP_SELF":      "/index.php",
		"REQUEST_URI":   "/posts%2fadd",
	}, nil, nil, nil, nil)
	if err != nil || reqEnc.GetAttribute("base") != "" || reqEnc.GetAttribute("webroot") != "/" || reqEnc.Path() != "/posts%2fadd" {
		t.Fatalf("UrlEncoded failed: base=%v webroot=%v path=%q err=%v", reqEnc.GetAttribute("base"), reqEnc.GetAttribute("webroot"), reqEnc.Path(), err)
	}

	// testCreateServerRequest
	cr, err := cakehttp.NewServerRequestFactory().CreateServerRequest(http.MethodGet, "https://cakephp.org/team", map[string]any{"foo": "bar"})
	if err != nil || cr.Method() != http.MethodGet || cr.RequestTarget() != "/team" || cr.EnvOr("FOO", "") != "bar" {
		t.Fatalf("CreateServerRequest failed: %v", err)
	}
}

// Ports: Http/ServerRequestFactoryTest::testFromGlobalsUrlModRewrite, Http/ServerRequestFactoryTest::testBaseUrlwithModRewriteAlias, Http/ServerRequestFactoryTest::testBaseUrlWithModRewriteAndIndexPhp, Http/ServerRequestFactoryTest::testFromGlobalsUrlModRewriteRootDir, Http/ServerRequestFactoryTest::testGetParamsWithDot, Http/ServerRequestFactoryTest::testGetParamWithUrlencodedElement
func TestServerRequestFactoryModRewrite(t *testing.T) {
	resetAppConfig(t)
	_ = core.AppConfig().Write("App.baseUrl", false)

	res, err := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/cake/repo/branches",
		"PHP_SELF":      "/urlencode me/webroot/index.php",
		"REQUEST_URI":   "/posts/view/1",
	}, nil, nil, nil, nil)
	if err != nil || res.GetAttribute("base") != "/urlencode%20me" || res.GetAttribute("webroot") != "/urlencode%20me/" || res.Path() != "/posts/view/1" {
		t.Fatalf("ModRewrite urlencode: base=%v webroot=%v path=%q err=%v", res.GetAttribute("base"), res.GetAttribute("webroot"), res.Path(), err)
	}

	res2, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/some/apps/where",
		"PHP_SELF":      "/webroot/index.php",
	}, nil, nil, nil, nil)
	if res2.GetAttribute("base") != "" || res2.GetAttribute("webroot") != "/" {
		t.Fatalf("ModRewrite webroot: base=%v webroot=%v", res2.GetAttribute("base"), res2.GetAttribute("webroot"))
	}

	// testBaseUrlwithModRewriteAlias
	_ = core.AppConfig().Write("App.base", "/control")
	rAlias, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/srv/www/public_html",
		"PHP_SELF":      "/control/index.php",
	}, nil, nil, nil, nil)
	if rAlias.GetAttribute("base") != "/control" || rAlias.GetAttribute("webroot") != "/control/" {
		t.Fatalf("ModRewrite alias 1 failed")
	}
	_ = core.AppConfig().Write("App.base", false)
	_ = core.AppConfig().Write("App.webroot", "newaffiliate")
	rAlias2, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/var/www/html",
		"PHP_SELF":      "/newaffiliate/index.php",
	}, nil, nil, nil, nil)
	if rAlias2.GetAttribute("base") != "" || rAlias2.GetAttribute("webroot") != "/" {
		t.Fatalf("ModRewrite alias 2 failed: base=%v webroot=%v", rAlias2.GetAttribute("base"), rAlias2.GetAttribute("webroot"))
	}
	_ = core.AppConfig().Delete("App")

	// testBaseUrlWithModRewriteAndIndexPhp
	rIdx, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"REQUEST_URI": "/cakephp/index.php/apples",
		"PHP_SELF":    "/cakephp/webroot/index.php/apples",
		"PATH_INFO":   "/apples",
	}, nil, nil, nil, nil)
	if rIdx.GetAttribute("base") != "/cakephp" || rIdx.GetAttribute("webroot") != "/cakephp/" || rIdx.RequestTarget() != "/index.php/apples" {
		t.Fatalf("index.php target = %q base=%v", rIdx.RequestTarget(), rIdx.GetAttribute("base"))
	}

	// testFromGlobalsUrlModRewriteRootDir
	rRoot, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/cake/repo/branches/1.2.x.x/webroot",
		"PHP_SELF":      "/index.php",
		"REQUEST_URI":   "/posts/add",
	}, nil, nil, nil, nil)
	if rRoot.GetAttribute("base") != "" || rRoot.GetAttribute("webroot") != "/" || rRoot.Path() != "/posts/add" {
		t.Fatalf("ModRewriteRootDir failed")
	}

	// testGetParamsWithDot & testGetParamWithUrlencodedElement
	rDot, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"PHP_SELF":    "/cake_dev/webroot/index.php",
		"REQUEST_URI": "/cake_dev/posts/index/add.add",
	}, nil, nil, nil, nil)
	if rDot.GetAttribute("base") != "/cake_dev" || len(rDot.QueryParams()) != 0 {
		t.Fatalf("GetParamsWithDot failed")
	}
	rUE, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"PHP_SELF":    "/cake_dev/webroot/index.php",
		"REQUEST_URI": "/cake_dev/posts/add/%E2%88%82%E2%88%82",
	}, nil, nil, nil, nil)
	if rUE.GetAttribute("base") != "/cake_dev" || len(rUE.QueryParams()) != 0 {
		t.Fatalf("GetParamWithUrlencodedElement failed")
	}
}

// Ports: Http/ServerRequestFactoryTest::testFromGlobalsUrlNoModRewriteWebrootDir, Http/ServerRequestFactoryTest::testFromGlobalsUrlNoModRewrite, Http/ServerRequestFactoryTest::testFromGlobalsUrlNoModRewriteRootDir, Http/ServerRequestFactoryTest::testBaseUrlWithAppAndWebrootInDirname, Http/ServerRequestFactoryTest::testBaseUrlAndWebrootWithBaseUrl, Http/ServerRequestFactoryTest::testEnvironmentDetection
func TestServerRequestFactoryNoModRewrite(t *testing.T) {
	resetAppConfig(t)

	// testFromGlobalsUrlNoModRewriteWebrootDir
	_ = core.AppConfig().Write("App", map[string]any{
		"dir": "app", "webroot": "www", "base": false, "baseUrl": "/cake/index.php",
	})
	r1, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT":   "/srv/sites",
		"SCRIPT_FILENAME": "/srv/sites/cake/www/index.php",
		"PHP_SELF":        "/cake/www/index.php/posts/index",
		"REQUEST_URI":     "/cake/www/index.php",
	}, nil, nil, nil, nil)
	if r1.GetAttribute("webroot") != "/cake/www/" || r1.GetAttribute("base") != "/cake/index.php" || r1.Path() != "/" {
		t.Fatalf("NoModRewriteWebrootDir: webroot=%v base=%v path=%q", r1.GetAttribute("webroot"), r1.GetAttribute("base"), r1.Path())
	}

	// testFromGlobalsUrlNoModRewrite
	_ = core.AppConfig().Write("App", map[string]any{
		"dir": "app", "webroot": "webroot", "base": false, "baseUrl": "/cake/index.php",
	})
	r2, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT":   "/srv/sites",
		"SCRIPT_FILENAME": "/srv/sites/cake/index.php",
		"PHP_SELF":        "/cake/index.php/posts/index",
		"REQUEST_URI":     "/cake/index.php/posts/index",
	}, nil, nil, nil, nil)
	if r2.GetAttribute("webroot") != "/cake/webroot/" || r2.GetAttribute("base") != "/cake/index.php" || r2.Path() != "/posts/index" {
		t.Fatalf("NoModRewrite: webroot=%v base=%v path=%q", r2.GetAttribute("webroot"), r2.GetAttribute("base"), r2.Path())
	}

	// testFromGlobalsUrlNoModRewriteRootDir
	_ = core.AppConfig().Write("App", map[string]any{
		"dir": "cake", "webroot": "webroot", "base": false, "baseUrl": "/index.php",
	})
	r3, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT":   "/srv/sites/cake",
		"SCRIPT_FILENAME": "/srv/sites/cake/index.php",
		"PHP_SELF":        "/index.php/posts/add",
		"REQUEST_URI":     "/index.php/posts/add",
	}, nil, nil, nil, nil)
	if r3.GetAttribute("webroot") != "/webroot/" || r3.GetAttribute("base") != "/index.php" || r3.Path() != "/posts/add" {
		t.Fatalf("NoModRewriteRootDir: webroot=%v base=%v path=%q", r3.GetAttribute("webroot"), r3.GetAttribute("base"), r3.Path())
	}

	// testBaseUrlWithAppAndWebrootInDirname
	_ = core.AppConfig().Delete("App")
	_ = core.AppConfig().Write("App.baseUrl", "/approval/index.php")
	r4, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/srv/sites/",
	}, nil, nil, nil, nil)
	if r4.GetAttribute("base") != "/approval/index.php" || r4.GetAttribute("webroot") != "/approval/webroot/" {
		t.Fatalf("approval failed: base=%v webroot=%v", r4.GetAttribute("base"), r4.GetAttribute("webroot"))
	}
	_ = core.AppConfig().Write("App.baseUrl", "/webrootable/index.php")
	r5, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/srv/sites/",
	}, nil, nil, nil, nil)
	if r5.GetAttribute("base") != "/webrootable/index.php" || r5.GetAttribute("webroot") != "/webrootable/webroot/" {
		t.Fatalf("webrootable failed: base=%v webroot=%v", r5.GetAttribute("base"), r5.GetAttribute("webroot"))
	}

	// testBaseUrlAndWebrootWithBaseUrl
	for _, tc := range []struct{ baseURL, wantBase, wantWebroot string }{
		{"/App/webroot/index.php", "/App/webroot/index.php", "/App/webroot/"},
		{"/App/index.php", "/App/index.php", "/App/webroot/"},
		{"/CakeBB/App/webroot/index.php", "/CakeBB/App/webroot/index.php", "/CakeBB/App/webroot/"},
		{"/CakeBB/index.php", "/CakeBB/index.php", "/CakeBB/webroot/"},
	} {
		_ = core.AppConfig().Write("App.baseUrl", tc.baseURL)
		r, _ := cakehttp.ServerRequestFromGlobals(nil, nil, nil, nil, nil)
		if r.GetAttribute("base") != tc.wantBase || r.GetAttribute("webroot") != tc.wantWebroot {
			t.Fatalf("%s: got base=%v webroot=%v", tc.baseURL, r.GetAttribute("base"), r.GetAttribute("webroot"))
		}
	}

	// testEnvironmentDetection (Apache no-rewrite document root set to webroot)
	_ = core.AppConfig().Write("App", map[string]any{
		"dir": "TestApp", "webroot": "webroot", "base": false, "baseUrl": "/index.php",
	})
	rEnv, _ := cakehttp.ServerRequestFromGlobals(map[string]any{
		"DOCUMENT_ROOT": "/srv/site/App/webroot",
		"REQUEST_URI":   "/index.php/posts/index",
		"PHP_SELF":      "/index.php/posts/index",
	}, nil, nil, nil, nil)
	if rEnv.GetAttribute("base") != "/index.php" || rEnv.GetAttribute("webroot") != "/" || rEnv.Path() != "/posts/index" {
		t.Fatalf("EnvDetection failed: base=%v webroot=%v path=%q", rEnv.GetAttribute("base"), rEnv.GetAttribute("webroot"), rEnv.Path())
	}
}

// Ports: Http/ServerRequestFactoryTest::testFromGlobalsWithFiles, Http/ServerRequestFactoryTest::testFilesNested, Http/ServerRequestFactoryTest::testFilesFlat, Http/ServerRequestFactoryTest::testFilesZeroithIndex, Http/ServerRequestFactoryTest::testFilesAsObjectsInRequestData, Http/ServerRequestFactoryTest::testFilesWithInvalidStructure
func TestServerRequestFactoryUploadedFiles(t *testing.T) {
	resetAppConfig(t)

	// testFromGlobalsWithFiles / testFilesFlat
	flat := map[string]any{
		"birth_cert": map[string]any{
			"name":     "born on.txt",
			"type":     "application/octet-stream",
			"tmp_name": "factories_test.go",
			"error":    0,
			"size":     123,
		},
	}
	rFlat, err := cakehttp.ServerRequestFromGlobals(nil, nil, nil, nil, flat)
	if err != nil {
		t.Fatalf("flat files: %v", err)
	}
	uf, ok := rFlat.Data("birth_cert").(*cakehttp.UploadedFile)
	if !ok || uf.ClientFilename() != "born on.txt" || uf.Error() != 0 || uf.ClientMediaType() != "application/octet-stream" || uf.Size() != 123 {
		t.Fatalf("flat file mismatch: %#v", rFlat.Data("birth_cert"))
	}

	// testFilesZeroithIndex
	zero := map[string]any{
		"0": map[string]any{
			"name":     "cake_sqlserver_patch.patch",
			"type":     "text/plain",
			"tmp_name": "factories_test.go",
			"error":    0,
			"size":     6271,
		},
	}
	rZero, err := cakehttp.ServerRequestFromGlobals(nil, nil, nil, nil, zero)
	if err != nil {
		t.Fatalf("zeroith file: %v", err)
	}
	if zf := rZero.UploadedFile("0"); zf == nil || zf.ClientFilename() != "cake_sqlserver_patch.patch" {
		t.Fatalf("zeroith upload mismatch: %#v", zf)
	}

	// testFilesNested
	nested := map[string]any{
		"pictures": map[string]any{
			"name":     []any{map[string]any{"file": "a-file.png"}, map[string]any{"file": "a-moose.png"}},
			"type":     []any{map[string]any{"file": "image/png"}, map[string]any{"file": "image/jpg"}},
			"tmp_name": []any{map[string]any{"file": "factories_test.go"}, map[string]any{"file": "factories_test.go"}},
			"error":    []any{map[string]any{"file": 0}, map[string]any{"file": 0}},
			"size":     []any{map[string]any{"file": 120}, map[string]any{"file": 2010}},
		},
		"image_main": map[string]any{
			"name":     map[string]any{"file": "born on.txt"},
			"type":     map[string]any{"file": "text/plain"},
			"tmp_name": map[string]any{"file": "factories_test.go"},
			"error":    map[string]any{"file": 0},
			"size":     map[string]any{"file": 10},
		},
	}
	rNested, err := cakehttp.ServerRequestFromGlobals(nil, nil, map[string]any{
		"image_main": map[string]any{"name": "Main"},
	}, nil, nested)
	if err != nil {
		t.Fatalf("nested files: %v", err)
	}
	if rNested.UploadedFile("pictures.0.file").ClientFilename() != "a-file.png" ||
		rNested.UploadedFile("pictures.1.file").ClientFilename() != "a-moose.png" ||
		rNested.UploadedFile("image_main.file").ClientFilename() != "born on.txt" ||
		rNested.Data("image_main.name") != "Main" {
		t.Fatalf("nested merge mismatch")
	}

	// testFilesAsObjectsInRequestData (replaces existing non-file array entry)
	rObj, err := cakehttp.ServerRequestFromGlobals(nil, nil, map[string]any{
		"flat": []any{"existing"},
	}, nil, map[string]any{
		"flat": map[string]any{
			"name": "flat.txt", "type": "text/plain", "tmp_name": "factories_test.go", "error": 0, "size": 1,
		},
	})
	if err != nil {
		t.Fatalf("files as objects: %v", err)
	}
	if _, ok := rObj.Data("flat").(*cakehttp.UploadedFile); !ok {
		t.Fatalf("expected *UploadedFile in data, got %T", rObj.Data("flat"))
	}

	// testFilesWithInvalidStructure
	_, err = cakehttp.ServerRequestFromGlobals(nil, nil, nil, nil, map[string]any{
		"0": map[string]any{"invalid": []any{"data"}},
	})
	if !errors.Is(err, cakehttp.ErrInvalidUploadedFile) {
		t.Fatalf("expected ErrInvalidUploadedFile, got %v", err)
	}
}
