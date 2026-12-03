package api

import (
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// pendingOperations lists operations in specs/openapi/v1.yaml that the
// server doesn't serve yet. Remove an entry in the change that implements
// it; the test fails while a served operation is still listed here.
var pendingOperations = []string{
	"POST /search/similar",                        // needs an embedding provider
	"GET /apps",                                   // app installation
	"POST /apps",                                  //
	"DELETE /apps/{appId}",                        //
	"POST /apps/{appId}/webhook/secret",           //
	"POST /apps/{appId}/webhook/enable",           //
	"DELETE /me/passkeys/{passkeyId}",             // human sign-in
	"DELETE /me/sessions/{sessionId}",             //
	"GET /auth/oidc/callback",                     //
	"GET /auth/oidc/providers",                    //
	"GET /auth/oidc/{providerId}/start",           //
	"GET /me/passkeys",                            //
	"GET /me/sessions",                            //
	"POST /auth/email-code",                       //
	"POST /auth/email-code/verify",                //
	"POST /auth/passkey/options",                  //
	"POST /auth/passkey/verify",                   //
	"POST /auth/sign-out",                         //
	"POST /me/passkeys",                           //
	"POST /me/passkeys/options",                   //
	"GET /invitations",                            // members and invitations
	"GET /members",                                //
	"GET /actors",                                 // actor directory
	"GET /exports/{exportId}",                     // export and import
	"GET /imports/{importId}",                     //
	"POST /exports",                               //
	"POST /imports",                               //
	"DELETE /model-providers/{role}",              // model providers
	"GET /model-providers",                        //
	"PUT /model-providers/{role}",                 //
	"DELETE /push-subscriptions/{subscriptionId}", // notifications and web push
	"GET /notifications",                          //
	"GET /notifications/unread-count",             //
	"GET /push-subscriptions",                     //
	"GET /push/vapid-public-key",                  //
	"POST /push-subscriptions",                    //
	"DELETE /me/connections/{grantId}",            // OAuth authorization code flow
	"GET /me/connections",                         //
	"GET /oauth/requests/{requestId}",             //
	"POST /oauth/requests/{requestId}/approve",    //
	"POST /oauth/requests/{requestId}/deny",       //
	"GET /apps/{appId}",                           // app installation
	"POST /apps/{appId}/update",                   //
}

// TestAPI_ServesEveryOperation checks that every operation in the OpenAPI
// document has a handler. The contract checker covers the other direction:
// a response from an endpoint the spec doesn't document fails the suite.
func TestAPI_ServesEveryOperation(t *testing.T) {
	c, err := loadContract()
	if err != nil {
		t.Fatal(err)
	}
	a := newTestAPI(fakePools{})
	param := regexp.MustCompile(`\{[^}]+\}`)
	var seen []string
	for _, rt := range c.routes {
		op := rt.method + " " + rt.template
		seen = append(seen, op)
		path := "/v1" + param.ReplaceAllString(rt.template, "0193a5e0-0000-7000-8000-000000000001")
		_, pattern := a.mux.Handler(httptest.NewRequest(rt.method, path, nil))
		served := RoutePattern(pattern) != "other" && strings.HasPrefix(pattern, rt.method+" ")
		pending := slices.Contains(pendingOperations, op)
		switch {
		case !served && !pending:
			t.Errorf("%s (%s) is in the spec but has no handler", op, rt.op["operationId"])
		case served && pending:
			t.Errorf("%s is served; remove it from pendingOperations", op)
		}
	}
	for _, op := range pendingOperations {
		if !slices.Contains(seen, op) {
			t.Errorf("pendingOperations lists %s, which is not in the spec", op)
		}
	}
}
