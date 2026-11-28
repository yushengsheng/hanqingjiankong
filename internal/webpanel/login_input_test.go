package webpanel

import (
	"strings"
	"testing"
)

func TestLoginTrimsUsernamePaddingButPreservesPasswordBytes(t *testing.T) {
	p, _ := setupPanel(t)
	good := request(p, "POST", "/api/login", `{"username":"  admin  ","password":"a-strong-test-password"}`, nil, "")
	if good.Code != 200 {
		t.Fatalf("padded username rejected: %d", good.Code)
	}
	bad := request(p, "POST", "/api/login", `{"username":"admin","password":" a-strong-test-password "}`, nil, "")
	if bad.Code != 401 {
		t.Fatalf("password padding must not be normalized: %d", bad.Code)
	}
	badCase := request(p, "POST", "/api/login", `{"username":"admin","password":"A-strong-test-password"}`, nil, "")
	if badCase.Code != 401 {
		t.Fatalf("password case must stay meaningful: %d", badCase.Code)
	}
	if strings.Contains(good.Body.String(), "password") {
		t.Fatal("secret reflected")
	}
}
