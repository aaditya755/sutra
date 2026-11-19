package ui

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestConsoleContentSecurityPolicy(t *testing.T) {
	for _, route := range []string{BasePath + "/", BasePath + "/console/workflows/order-1", BasePath + "/guide"} {
		t.Run(route, func(t *testing.T) {
			rec := httptest.NewRecorder()
			Handler().ServeHTTP(rec, httptest.NewRequest("GET", route, nil))
			if rec.Code != 200 {
				t.Fatalf("status = %d", rec.Code)
			}
			policy := rec.Header().Get("Content-Security-Policy")
			if !strings.Contains(policy, "font-src 'self' data:") {
				t.Fatalf("bundled fonts blocked: %s", policy)
			}
			if !strings.Contains(policy, "script-src 'self'") || strings.Contains(policy, "script-src 'self' 'unsafe-inline'") {
				t.Fatalf("scripts must remain same-origin: %s", policy)
			}
		})
	}
}

// App routes (including ones with dots, like workflow IDs) get the HTML page.
func TestAppRoutesServeHTML(t *testing.T) {
	for _, route := range []string{
		BasePath + "/",
		BasePath,
		BasePath + "/console/workflows/order-1.v2",
		BasePath + "/console/schedules/nightly",
		BasePath + "/login",
	} {
		rec := httptest.NewRecorder()
		Handler().ServeHTTP(rec, httptest.NewRequest("GET", route, nil))
		if rec.Code != 200 || !strings.Contains(strings.ToLower(rec.Body.String()), "<html") {
			t.Fatalf("%s: status %d, want the HTML page", route, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
			t.Fatalf("%s: Cache-Control = %q, want no-store", route, cc)
		}
	}
}

// Missing static files get a 404, never the HTML page (rolling-deploy safety).
func TestMissingAssetsAre404(t *testing.T) {
	for _, route := range []string{
		BasePath + "/assets/index-NEWHASH.js",
		BasePath + "/assets/style-NEWHASH.css",
		BasePath + "/assets/",
		BasePath + "/assets",
		BasePath + "/missing.js",
	} {
		rec := httptest.NewRecorder()
		Handler().ServeHTTP(rec, httptest.NewRequest("GET", route, nil))
		if rec.Code != 404 {
			t.Fatalf("%s: status %d, want 404", route, rec.Code)
		}
		if strings.Contains(strings.ToLower(rec.Body.String()), "<html") {
			t.Fatalf("%s: got an HTML page for a missing file", route)
		}
	}
}

func TestOnlyGetAndHead(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("POST", BasePath+"/", nil))
	if rec.Code != 405 {
		t.Fatalf("POST status %d, want 405", rec.Code)
	}
	rec = httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("HEAD", BasePath+"/", nil))
	if rec.Code != 200 {
		t.Fatalf("HEAD status %d, want 200", rec.Code)
	}
}

// "../" can never reach files outside the embedded console.
func TestNoPathEscape(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("GET", BasePath+"/../../../etc/passwd", nil))
	if strings.Contains(rec.Body.String(), "root:") {
		t.Fatal("served a file outside the console")
	}
}
