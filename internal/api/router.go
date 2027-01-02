package api

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/netip"
	"runtime/debug"
	"time"

	"github.com/meadowboard/server/internal/clientmeta"
	"github.com/meadowboard/server/internal/domain"
	"github.com/meadowboard/server/internal/mail"
	"github.com/meadowboard/server/internal/push"
	"github.com/meadowboard/server/internal/secrets"
)

// Options are the dependencies of the public API.
type Options struct {
	Messages  Messages
	Routing   WorkspaceRouting
	Directory WorkspaceDirectory
	Pools     WorkspacePools
	Log       *slog.Logger
	Clock     domain.Clock
	IDs       domain.IDGenerator
	Limits    RateLimits
	// TrustedProxies are the reverse proxies whose X-Forwarded-For header
	// is believed when finding a client's address (MB_TRUSTED_PROXIES).
	TrustedProxies []netip.Prefix
	// ReplayWindow is how far back the sync feed replays events; zero
	// means the default of 30 days.
	ReplayWindow time.Duration
	// Metrics, when set, records mutations and rate limiting.
	Metrics *Metrics
	// VAPID is the deployment's Web Push key; nil when push is not
	// configured (MB_VAPID_PRIVATE_KEY).
	VAPID *push.VAPID
	// SecretKey seals stored secrets such as model provider API keys; nil
	// when MB_SECRET_KEY is not set, and then none can be stored.
	SecretKey *secrets.Key
	// ModelProviders limits the providers a workspace may configure.
	ModelProviders ModelProviderPolicy
	// Models makes the test request before a provider is saved;
	// &models.Client{} when nil.
	Models ModelProber
	// Embedder embeds search text for similar items; &models.Client{}
	// when nil.
	Embedder ModelEmbedder
	// Chat talks to the workspace's chat model for the setup assistant;
	// &models.Client{} when nil.
	Chat ModelChatter
	// Accounts holds sign-in codes and sessions; nil turns human sign-in
	// off.
	Accounts Accounts
	// Mailer sends emails such as sign-in codes; nil when MB_SMTP_URL is
	// not set, and then none are sent.
	Mailer mail.Sender
	// EmailText formats the emails.
	EmailText EmailText
	// InvitationEmails says whether invitations are emailed, which needs
	// a mail server and the workspaces' public URLs.
	InvitationEmails bool
	// ClientMetadata fetches client ID metadata documents;
	// &clientmeta.Fetcher{} when nil.
	ClientMetadata ClientMetadataFetcher
	// AppManifests fetches app manifests; &appmanifest.Fetcher{} when
	// nil.
	AppManifests ManifestFetcher
	// AppCalls makes signed calls to apps, such as declarative UI
	// renders; &webhooks.Sender{} when nil.
	AppCalls AppCaller
	// OIDCProviders are the OIDC providers people can sign in with
	// (MB_OIDC_PROVIDERS).
	OIDCProviders []OIDCProvider
	// OIDCClient talks to the OIDC providers; a client with a 10 second
	// timeout when nil.
	OIDCClient *http.Client
	// OIDCWorkspaceClient talks to workspaces' own OIDC providers; nil
	// means a client that reaches only public addresses, or any address
	// when OIDCAllowHTTP is set.
	OIDCWorkspaceClient *http.Client
	// OIDCAllowHTTP lets a workspace's own OIDC providers use http
	// issuers and private addresses (MB_OIDC_ALLOW_HTTP).
	OIDCAllowHTTP bool
}

// ClientMetadataFetcher fetches the metadata document of a client whose
// client_id is a URL.
type ClientMetadataFetcher interface {
	Fetch(ctx context.Context, id string, now time.Time) (clientmeta.Document, error)
}

// API is the public HTTP API: /v1 and the OAuth endpoints under /oauth.
type API struct {
	opts    Options
	mux     *http.ServeMux
	limits  *rateLimiter
	streams *streamHub
	oidc    oidcClients
	// mcp is the server's MCP endpoint, which the setup assistant talks
	// to; nil until SetMCP.
	mcp http.Handler

	// observe, when set, sees every response the API writes. Tests use it
	// to check responses against the OpenAPI document.
	observe func(r *http.Request, status int, header http.Header, body []byte)
}

// New returns the API with no endpoints registered yet. Endpoints are
// registered with Handle; every one runs inside a resolved workspace.
func New(opts Options) *API {
	if opts.ClientMetadata == nil {
		opts.ClientMetadata = &clientmeta.Fetcher{}
	}
	a := &API{opts: opts, mux: http.NewServeMux(), limits: newRateLimiter(opts.Clock, opts.Limits), streams: newStreamHub()}
	a.limits.metrics = opts.Metrics
	a.mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		writeProblem(w, r, opts.Messages, http.StatusNotFound, "problem.not_found")
	})
	a.HandleAuthenticated("GET /v1/me", http.HandlerFunc(a.getMe))
	a.Handle("POST /oauth/token", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.limits.allow(w, r, a.opts.Messages, "ip:"+a.clientIP(r), a.limits.requests) {
			a.postToken(w, r)
		}
	}))
	a.Handle("POST /oauth/register", http.HandlerFunc(a.registerClient))
	a.Handle("POST /oauth/revoke", http.HandlerFunc(a.revokeToken))
	a.Handle("GET /.well-known/oauth-authorization-server", http.HandlerFunc(a.authorizationServerMetadata))
	a.Handle("GET /.well-known/oauth-protected-resource/{resource}", http.HandlerFunc(a.protectedResourceMetadata))
	a.HandleAuthenticated("GET /v1/me/connections", http.HandlerFunc(a.listConnections))
	a.HandleAuthenticated("DELETE /v1/me/connections/{grantId}", http.HandlerFunc(a.revokeConnection))
	a.Handle("GET /oauth/authorize", http.HandlerFunc(a.authorize))
	a.HandleAuthenticated("GET /v1/oauth/requests/{requestId}", http.HandlerFunc(a.getOAuthRequest))
	a.HandleAuthenticated("POST /v1/oauth/requests/{requestId}/approve", http.HandlerFunc(a.approveOAuthRequest))
	a.HandleAuthenticated("POST /v1/oauth/requests/{requestId}/deny", http.HandlerFunc(a.denyOAuthRequest))
	a.HandleAuthenticated("GET /v1/projects", http.HandlerFunc(a.listProjects))
	a.HandleAuthenticated("POST /v1/items/query", http.HandlerFunc(a.queryItems))
	a.HandleAuthenticated("POST /v1/insights/series", http.HandlerFunc(a.getInsightSeries))
	a.HandleAuthenticated("GET /v1/teams", http.HandlerFunc(a.listTeams))
	a.HandleAuthenticated("GET /v1/config", http.HandlerFunc(a.getConfig))
	a.HandleAuthenticated("GET /v1/config/schema", http.HandlerFunc(a.getConfigSchema))
	a.HandleAuthenticated("GET /v1/playbooks", http.HandlerFunc(a.listPlaybooks))
	a.HandleAuthenticated("POST /v1/playbooks/{playbookId}/render", http.HandlerFunc(a.renderPlaybook))
	a.HandleAuthenticated("GET /v1/views", http.HandlerFunc(a.listViews))
	a.HandleAuthenticated("GET /v1/views/{viewId}", http.HandlerFunc(a.getView))
	a.HandleAuthenticated("GET /v1/teams/{teamId}", http.HandlerFunc(a.getTeam))
	a.HandleAuthenticated("GET /v1/projects/{projectId}", http.HandlerFunc(a.getProject))
	a.HandleAuthenticated("GET /v1/projects/{projectId}/items", http.HandlerFunc(a.listItems))
	a.HandleAuthenticated("POST /v1/projects/{projectId}/next-item", http.HandlerFunc(a.claimNextItem))
	a.HandleAuthenticated("GET /v1/items/{itemId}", http.HandlerFunc(a.getItem))
	a.HandleAuthenticated("GET /v1/item-refs/{ref}", http.HandlerFunc(a.getItemByRef))
	a.HandleAuthenticated("GET /v1/items/{itemId}/comments", http.HandlerFunc(a.listComments))
	a.HandleAuthenticated("GET /v1/items/{itemId}/worklogs", http.HandlerFunc(a.listWorklogs))
	a.HandleAuthenticated("GET /v1/projects/{projectId}/updates", http.HandlerFunc(a.listProjectUpdates))
	a.HandleAuthenticated("GET /v1/projects/{projectId}/documents", http.HandlerFunc(a.listDocuments))
	a.HandleAuthenticated("GET /v1/projects/{projectId}/links", http.HandlerFunc(a.listProjectLinks))
	a.HandleAuthenticated("GET /v1/documents/{documentId}", http.HandlerFunc(a.getDocument))
	a.HandleAuthenticated("GET /v1/projects/{projectId}/templates", http.HandlerFunc(a.listItemTemplates))
	a.HandleAuthenticated("GET /v1/intakes", http.HandlerFunc(a.listIntakes))
	a.HandleAuthenticated("GET /v1/requests", http.HandlerFunc(a.listRequests))
	a.HandleAuthenticated("GET /v1/held-submissions", http.HandlerFunc(a.listHeldSubmissions))
	a.HandleAuthenticated("GET /v1/requests/{requestId}", http.HandlerFunc(a.getRequest))
	a.HandleAuthenticated("GET /v1/initiatives", http.HandlerFunc(a.listInitiatives))
	a.HandleAuthenticated("GET /v1/items/{itemId}/events", http.HandlerFunc(a.getItemTimeline))
	a.HandleAuthenticated("GET /v1/actors/{actorId}/events", http.HandlerFunc(a.getActorActivity))
	a.HandleAuthenticated("GET /v1/change-sets", http.HandlerFunc(a.listChangeSets))
	a.HandleAuthenticated("GET /v1/change-sets/{changeSetId}", http.HandlerFunc(a.getChangeSet))
	a.HandleAuthenticated("POST /v1/change-sets/{changeSetId}/preview", http.HandlerFunc(a.previewChangeSet))
	a.HandleAuthenticated("GET /v1/proposals", http.HandlerFunc(a.listProposals))
	a.HandleAuthenticated("GET /v1/proposals/{proposalId}", http.HandlerFunc(a.getProposal))
	a.HandleAuthenticated("GET /v1/actors", http.HandlerFunc(a.listActors))
	a.Handle("GET /v1/support/intakes/{key}", http.HandlerFunc(a.getSupportIntake))
	a.Handle("POST /v1/support/email-code", http.HandlerFunc(a.requestSupportEmailCode))
	a.Handle("POST /v1/support/email-code/verify", http.HandlerFunc(a.verifySupportEmailCode))
	a.Handle("POST /v1/support/sign-out", http.HandlerFunc(a.signOutSupport))
	a.Handle("GET /v1/support/me", http.HandlerFunc(a.getSupportMe))
	a.Handle("GET /v1/support/requests", http.HandlerFunc(a.listSupportRequests))
	a.Handle("POST /v1/support/requests", http.HandlerFunc(a.sendSupportRequest))
	a.Handle("GET /v1/support/requests/{requestId}", http.HandlerFunc(a.getSupportRequest))
	a.Handle("POST /v1/support/requests/{requestId}/messages", http.HandlerFunc(a.sendSupportMessage))
	a.Handle("POST /v1/auth/email-code", http.HandlerFunc(a.requestEmailCode))
	a.Handle("POST /v1/auth/email-code/verify", http.HandlerFunc(a.verifyEmailCode))
	a.HandleAuthenticated("POST /v1/auth/sign-out", http.HandlerFunc(a.signOut))
	a.HandleAuthenticated("GET /v1/me/sessions", http.HandlerFunc(a.listSessions))
	a.HandleAuthenticated("DELETE /v1/me/sessions", http.HandlerFunc(a.endAllSessions))
	a.HandleAuthenticated("DELETE /v1/me/sessions/{sessionId}", http.HandlerFunc(a.endSession))
	a.Handle("POST /v1/auth/passkey/options", http.HandlerFunc(a.passkeySignInOptions))
	a.Handle("POST /v1/auth/passkey/verify", http.HandlerFunc(a.verifyPasskeySignIn))
	a.Handle("GET /v1/auth/oidc/providers", http.HandlerFunc(a.listOidcProviders))
	a.Handle("GET /v1/auth/oidc/{providerId}/start", http.HandlerFunc(a.startOidcSignIn))
	a.Handle("GET /v1/auth/oidc/callback", http.HandlerFunc(a.finishOidcSignIn))
	a.HandleAuthenticated("POST /v1/me/passkeys/options", http.HandlerFunc(a.passkeyRegistrationOptions))
	a.HandleAuthenticated("POST /v1/me/passkeys", http.HandlerFunc(a.addPasskey))
	a.HandleAuthenticated("GET /v1/me/passkeys", http.HandlerFunc(a.listPasskeys))
	a.HandleAuthenticated("DELETE /v1/me/passkeys/{passkeyId}", http.HandlerFunc(a.removePasskey))
	a.HandleAuthenticated("GET /v1/members", http.HandlerFunc(a.listMembers))
	a.HandleAuthenticated("GET /v1/invitations", http.HandlerFunc(a.listInvitations))
	a.HandleAuthenticated("GET /v1/notifications", http.HandlerFunc(a.listNotifications))
	a.HandleAuthenticated("GET /v1/notifications/unread-count", http.HandlerFunc(a.getUnreadNotificationCount))
	a.HandleAuthenticated("GET /v1/notifications/preferences", http.HandlerFunc(a.getNotificationPreferences))
	a.HandleAuthenticated("GET /v1/favorites", http.HandlerFunc(a.listFavorites))
	a.HandleAuthenticated("GET /v1/preferences", http.HandlerFunc(a.getPreferences))
	a.HandleAuthenticated("GET /v1/timer", http.HandlerFunc(a.getTimer))
	a.HandleAuthenticated("GET /v1/timesheet", http.HandlerFunc(a.getTimesheet))
	a.HandleAuthenticated("GET /v1/timesheet/entries", http.HandlerFunc(a.listTimesheetEntries))
	a.HandleAuthenticated("GET /v1/push/vapid-public-key", http.HandlerFunc(a.getVapidPublicKey))
	a.HandleAuthenticated("POST /v1/exports", http.HandlerFunc(a.createExport))
	a.HandleAuthenticated("GET /v1/exports/{exportId}", http.HandlerFunc(a.getExport))
	a.Handle("GET /v1/exports/{exportId}/download", http.HandlerFunc(a.downloadExport))
	a.HandleAuthenticated("POST /v1/imports", http.HandlerFunc(a.createImport))
	a.HandleAuthenticated("GET /v1/imports/{importId}", http.HandlerFunc(a.getImport))
	a.HandleAuthenticated("GET /v1/apps", http.HandlerFunc(a.listApps))
	a.HandleAuthenticated("POST /v1/apps", http.HandlerFunc(a.installApp))
	a.HandleAuthenticated("POST /v1/apps/manifest-preview", http.HandlerFunc(a.previewAppManifest))
	a.HandleAuthenticated("GET /v1/apps/{appId}", http.HandlerFunc(a.getApp))
	a.HandleAuthenticated("DELETE /v1/apps/{appId}", http.HandlerFunc(a.uninstallApp))
	a.HandleAuthenticated("POST /v1/apps/{appId}/update", http.HandlerFunc(a.updateApp))
	a.HandleAuthenticated("POST /v1/apps/{appId}/ui", http.HandlerFunc(a.renderAppUi))
	a.HandleAuthenticated("GET /v1/app-tools", http.HandlerFunc(a.listAppTools))
	a.HandleAuthenticated("POST /v1/app-tools/{toolName}", http.HandlerFunc(a.callAppTool))
	a.HandleAuthenticated("POST /v1/apps/{appId}/webhook/secret", http.HandlerFunc(a.rotateWebhookSecret))
	a.HandleAuthenticated("POST /v1/apps/{appId}/webhook/enable", http.HandlerFunc(a.enableWebhook))
	a.HandleAuthenticated("POST /v1/assistant/setup", http.HandlerFunc(a.assistSetup))
	a.HandleAuthenticated("GET /v1/deleted-content", http.HandlerFunc(a.listDeletedContent))
	a.HandleAuthenticated("GET /v1/erasure-holds", http.HandlerFunc(a.listErasureHolds))
	a.HandleAuthenticated("GET /v1/model-providers", http.HandlerFunc(a.listModelProviders))
	a.HandleAuthenticated("PUT /v1/model-providers/{role}", http.HandlerFunc(a.setModelProvider))
	a.HandleAuthenticated("DELETE /v1/model-providers/{role}", http.HandlerFunc(a.removeModelProvider))
	a.HandleAuthenticated("GET /v1/oidc-providers", http.HandlerFunc(a.listWorkspaceOidcProviders))
	a.HandleAuthenticated("POST /v1/oidc-providers", http.HandlerFunc(a.createOidcProvider))
	a.HandleAuthenticated("PUT /v1/oidc-providers/{providerId}", http.HandlerFunc(a.updateOidcProvider))
	a.HandleAuthenticated("DELETE /v1/oidc-providers/{providerId}", http.HandlerFunc(a.removeOidcProvider))
	a.HandleAuthenticated("GET /v1/push-subscriptions", http.HandlerFunc(a.listPushSubscriptions))
	a.HandleAuthenticated("POST /v1/push-subscriptions", http.HandlerFunc(a.createPushSubscription))
	a.HandleAuthenticated("DELETE /v1/push-subscriptions/{subscriptionId}", http.HandlerFunc(a.deletePushSubscription))
	a.HandleAuthenticated("GET /v1/agents", http.HandlerFunc(a.listAgents))
	a.HandleAuthenticated("GET /v1/agents/{agentId}", http.HandlerFunc(a.getAgent))
	a.HandleAuthenticated("GET /v1/agents/{agentId}/stats", http.HandlerFunc(a.getAgentStats))
	a.HandleAuthenticated("GET /v1/search/items", http.HandlerFunc(a.searchItems))
	a.HandleAuthenticated("POST /v1/search/similar", http.HandlerFunc(a.findSimilarItems))
	a.HandleAuthenticated("POST /v1/agents/{agentId}/client-secret", http.HandlerFunc(a.createAgentClientSecret))
	a.HandleAuthenticated("GET /v1/sync/snapshot", http.HandlerFunc(a.syncSnapshot))
	a.HandleAuthenticated("GET /v1/sync/events", http.HandlerFunc(a.syncEvents))
	a.HandleAuthenticated("GET /v1/sync/stream", http.HandlerFunc(a.syncStream))
	a.HandleAuthenticated("GET /v1/mutations", http.HandlerFunc(a.listMutations))
	a.HandleAuthenticated("POST /v1/mutations", http.HandlerFunc(a.submitMutation))
	return a
}

// Handle registers an endpoint. pattern uses net/http patterns and must
// start with a method and /v1/, for example "GET /v1/me".
func (a *API) Handle(pattern string, h http.Handler) {
	a.mux.Handle(pattern, h)
}

// ServeHTTP serves the API.
func (a *API) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := withWorkspace(a.mux, a.opts.Routing, a.opts.Directory, a.opts.Pools, a.opts.Messages, a.opts.Log)
	if a.observe != nil && r.Header.Get("Upgrade") == "" {
		c := &capture{ResponseWriter: w, status: http.StatusOK}
		recoverAsProblem(h, a.opts.Messages, a.opts.Log).ServeHTTP(c, r)
		a.observe(r, c.status, w.Header(), c.body.Bytes())
		return
	}
	recoverAsProblem(h, a.opts.Messages, a.opts.Log).ServeHTTP(w, r)
}

// capture records a response while writing it.
type capture struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	body        bytes.Buffer
}

func (c *capture) WriteHeader(status int) {
	if !c.wroteHeader {
		c.status, c.wroteHeader = status, true
	}
	c.ResponseWriter.WriteHeader(status)
}

func (c *capture) Write(b []byte) (int, error) {
	c.wroteHeader = true
	c.body.Write(b)
	return c.ResponseWriter.Write(b)
}

func recoverAsProblem(next http.Handler, msgs Messages, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if v == http.ErrAbortHandler { //nolint:errorlint // sentinel compared as net/http does
					panic(v)
				}
				log.ErrorContext(r.Context(), "panic serving request", "panic", v, "stack", string(debug.Stack()))
				writeProblem(w, r, msgs, http.StatusInternalServerError, "problem.internal")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
