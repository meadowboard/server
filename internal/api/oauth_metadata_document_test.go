package api

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/meadowboard/server/internal/clientmeta"
)

// fakeClientMetadata serves documents from a map; a missing one fails
// like an unreachable URL.
type fakeClientMetadata map[string]clientmeta.Document

func (f fakeClientMetadata) Fetch(_ context.Context, id string, _ time.Time) (clientmeta.Document, error) {
	doc, ok := f[id]
	if !ok {
		return clientmeta.Document{}, clientmeta.ErrInvalid
	}
	return doc, nil
}

const metadataClientID = "https://assistant.example.org/oauth/client.json"

func newMetadataDocumentEnv(t *testing.T, doc clientmeta.Document) (*oauthEnv, fakeClientMetadata) {
	t.Helper()
	env := newOAuthEnv(t)
	docs := fakeClientMetadata{metadataClientID: doc}
	env.api.opts.ClientMetadata = docs
	env.clientID = metadataClientID
	return env, docs
}

func validMetadataDocument() clientmeta.Document {
	return clientmeta.Document{ClientID: metadataClientID, ClientName: " Desk assistant ", LogoURI: "https://assistant.example.org/logo.png",
		RedirectURIs: []string{"http://127.0.0.1/callback"}, TokenEndpointAuthMethod: "none", GrantTypes: []string{"authorization_code"}}
}

func TestOAuthMetadataDocument_Flow(t *testing.T) {
	env, docs := newMetadataDocumentEnv(t, validMetadataDocument())
	ada := env.signIn(t, "ada@example.org")

	// The consent page names the client and its host.
	id := env.requestID(t)
	rec := env.do(http.MethodGet, "/v1/oauth/requests/"+id, "", ada, "")
	var got oauthRequestJSON
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Client.ClientID != metadataClientID ||
		got.Client.Kind != "metadata_document" || got.Client.Name != "Desk assistant" || got.Client.ClientHost == nil ||
		*got.Client.ClientHost != "assistant.example.org" || got.Client.LogoURI == nil || *got.Client.LogoURI != "https://assistant.example.org/logo.png" {
		t.Fatalf("request = %d %s", rec.Code, rec.Body)
	}

	// The client exchanges the code and refreshes with its URL as client_id.
	code := redirectParams(t, env.decide(ada, id, "approve", `{"scopes":["items:read"],"new_agent":{"display_name":"Desk assistant"}}`)).Get("code")
	status, tok := env.exchange(code, nil)
	if status != http.StatusOK || tok.RefreshToken == "" || !env.works(t, tok.AccessToken) {
		t.Fatalf("exchange = %d %+v", status, tok)
	}
	if status, tok = env.refresh(tok.RefreshToken); status != http.StatusOK || !env.works(t, tok.AccessToken) {
		t.Fatalf("refresh = %d %+v", status, tok)
	}

	// The connection shows the client, and still names its host when the
	// document can't be fetched any more.
	connections := func() []oauthGrantJSON {
		t.Helper()
		rec := env.do(http.MethodGet, "/v1/me/connections", "", ada, "")
		var out struct {
			Connections []oauthGrantJSON `json:"connections"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK || len(out.Connections) != 1 {
			t.Fatalf("connections = %d %s", rec.Code, rec.Body)
		}
		return out.Connections
	}
	if c := connections()[0].Client; c.Kind != "metadata_document" || c.Name != "Desk assistant" || c.ClientHost == nil {
		t.Fatalf("client = %+v", c)
	}
	delete(docs, metadataClientID)
	if c := connections()[0].Client; c.Kind != "metadata_document" || c.Name != "" || c.ClientHost == nil || *c.ClientHost != "assistant.example.org" {
		t.Fatalf("client without its document = %+v", c)
	}
}

func TestOAuthMetadataDocument_Refused(t *testing.T) {
	for name, change := range map[string]func(*clientmeta.Document){
		"confidential client": func(d *clientmeta.Document) { d.TokenEndpointAuthMethod = "client_secret_basic" },
		"no name":             func(d *clientmeta.Document) { d.ClientName = " " },
		"no redirect URIs":    func(d *clientmeta.Document) { d.RedirectURIs = nil },
		"http redirect URI": func(d *clientmeta.Document) {
			d.RedirectURIs = append(d.RedirectURIs, "http://assistant.example.org/cb")
		},
		"implicit grant":       func(d *clientmeta.Document) { d.GrantTypes = []string{"implicit"} },
		"token response":       func(d *clientmeta.Document) { d.ResponseTypes = []string{"token"} },
		"unreachable document": nil,
	} {
		t.Run(name, func(t *testing.T) {
			doc := validMetadataDocument()
			env, docs := newMetadataDocumentEnv(t, doc)
			if change == nil {
				delete(docs, metadataClientID)
			} else {
				change(&doc)
				docs[metadataClientID] = doc
			}
			assertProblem(t, env.authorize(nil), http.StatusBadRequest, "oauth.client_invalid")
		})
	}

	env, _ := newMetadataDocumentEnv(t, validMetadataDocument())
	assertProblem(t, env.authorize(map[string]string{"redirect_uri": "https://assistant.example.org/cb"}), http.StatusBadRequest, "oauth.redirect_uri_invalid")
	assertProblem(t, env.authorize(map[string]string{"client_id": "http://assistant.example.org/oauth/client.json"}), http.StatusBadRequest, "oauth.client_invalid")
}

func TestOAuthMetadataDocument_Discovery(t *testing.T) {
	env := newOAuthEnv(t)
	rec := env.get("/.well-known/oauth-authorization-server", "")
	var meta map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &meta); err != nil || meta["client_id_metadata_document_supported"] != true {
		t.Fatalf("metadata = %d %s", rec.Code, rec.Body)
	}
}
