package hub

import (
	"net/http/httptest"
	"testing"
)

// "donutwall install" on a machine outside looks at the wall to see whether it has arrived. Who knows the token may do that.
func TestTheTokenOpensTheWallFromOutside(t *testing.T) {
	h := hubWith(t, t.TempDir(), `{}`)
	for token, want := range map[string]int{h.token: 200, "wrong": 403, "": 403} {
		r := httptest.NewRequest("GET", "/api/state", nil)
		r.RemoteAddr = "203.0.113.9:1"
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		if h.routes().ServeHTTP(w, r); w.Code != want {
			t.Errorf("token %q: got %d, want %d", token, w.Code, want)
		}
	}
}
