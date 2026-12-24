// Package gemini manages Gemini accounts signed in through the Google
// Antigravity clients (desktop app 2.x, IDE and the agy CLI) and reads their
// Cloud Code quota.
//
// # Official login
//
// The official credential is a JSON document.
//
//	{"token":{"access_token","token_type","refresh_token","expiry"},"auth_method","id_token"?,"id_token_email"?}
//
// Each load checks agy's session marker under ~/.gemini. Normally,
// antigravity-unified-session selects the "antigravity-unified" account
// in keychain service "gemini". Its only fallback is the mirror file
// antigravity-cli/antigravity-oauth-token-unified.
//
// On Linux (WSL, SSH or no session bus), or with
// AGY_CLI_FORCE_FILE_TOKEN_STORAGE set to "1" or "true", the marker is
// antigravity-cli/antigravity-oauth-token-unified-session instead. It
// selects only the existing CLI file above. If that file is missing,
// installation returns ErrOfficialCredentialMissing and the current
// account stays unchanged.
//
// A missing marker selects the legacy account "antigravity", followed
// by jetski-standalone-oauth-token and antigravity-cli/antigravity-oauth-token.
// AGY_UNIFIED_LOGIN skips the marker check and selects the legacy login
// unless unset, empty, "1", "true" or "on". Both environment variables
// ignore case and surrounding whitespace. Quosparr never changes the
// markers or falls back to credentials from the other mode.
//
// On macOS the keychain value is "go-keyring-base64:" followed by the
// base64 of the JSON. Reads and writes use /usr/bin/security with the
// secret supplied only on stdin. On Windows (target "gemini:<account>")
// and Linux (Secret Service) the raw JSON goes through go-keyring.
//
// Each write uses the same targets through verification and rollback.
// It updates the selected keychain item and only existing mirror files,
// or just the CLI file for file-only Unified Login. Each target is read
// back. On failure Quosparr restores and verifies the previous state,
// returning a *PartialWriteError if restoration fails. Token rewrites
// preserve unknown JSON fields. The pre-2.0 state database is unsupported.
//
// # Library
//
// Managed accounts live in <Quosparr data>/accounts, shared with the other
// providers: gemini-index.json plus one gemini-<hash> directory per account
// holding credential.json (0600, atomic writes).
// The index never holds tokens. The account key is the Google subject
// ("sub") or, if unknown, the case-folded email. IDs are "gemini-" plus
// the stable hash of that key. Local identification of a valid official
// login tries a matching managed refresh token, then an id_token with both
// sub and email, then the top-level id_token_email. Pasted credentials
// and file imports cannot establish identity from that field alone. Sync can
// query userinfo when the local identity is unknown.
//
// Browser sign-in and pasted credentials set the first official login
// when the library is empty and no official login exists. Explicit
// switches and refreshing or pasting the current account's credentials
// also update the official login. Refreshing any other account changes
// only its managed copy. Packs (shared transfer format, provider "gemini")
// and previewed files only ever write the library. The current account
// cannot be removed. All module operations are serialized. A switch is
// refused while Antigravity or agy runs unless the caller allows it.
// Restarting those clients is the caller's job.
//
// # Tokens and quota
//
// Access tokens are renewed RefreshSkew (15 minutes) before expiry with the
// refresh_token grant of the Antigravity OAuth client. A response without a
// new refresh token or id_token keeps the old ones. invalid_grant means the
// user has to sign in again.
//
// When installed, agy reads quota for the locally identified official
// account. The CLI output is attributed only if its official login still
// matches that account. Both quota and ACP plan invocations route their
// network traffic through Quosparr's netx proxy bridge (stripping inherited
// proxy environment variables so real proxy credentials never enter the child
// process, and failing closed when netx is blocked), disable agy's background
// auto-updater via AGY_CLI_DISABLE_AUTO_UPDATE=true (stripping inherited
// overrides), and run inside a managed process tree (a non-breakaway Job
// Object on Windows, a process group on Unix) so timeouts, cancellations, and
// completion never leave orphan descendants behind. RefreshAll skips other
// accounts and leaves their cache and metadata intact. Sync follows the
// official login without reading quota and can resolve accounts that lack a
// local identity.
//
// The usage output has no plan, so an agy reading takes it from the CLI's
// ACP server ("agy acp"): initialize, and only when it announces
// _meta.antigravity.tier, authenticate, whose response carries
// _meta.antigravity.tier {id, name}; the id goes through the tier rule below.
// The server persists the authenticate method in
// antigravity-cli/cache/acp-auth-state.json, so a saved oauth-personal or
// oauth-business choice is reused, any other saved method skips the request,
// and with nothing saved only a consumer login (auth_method "consumer" or
// unset) asks with oauth-personal. Scheduled reads reuse a known cached plan;
// an ACP failure keeps the cached plan and never fails the quota reading. The
// plan falls under the same before-and-after login check as the quota.
//
// Direct credential requests to Cloud Code require explicit opt-in and an
// absent agy CLI. On that path RefreshAll reads each managed account in
// order, even without a current login. A non-current account uses its
// managed copy. An installed CLI's failure does not trigger a direct read.
// RefreshCurrent, RefreshAccount and RefreshAll are on-demand operations.
// RefreshScheduled reads the current account and honors direct HTTP 429
// backoff. Skipped reads retain cached quota without recording an error.
//
// A direct quota reading is exactly two requests: loadCodeAssist, then
// retrieveUserQuotaSummary. Accounts are never onboarded and the model list
// is never requested; snapshots cached by earlier versions may still carry
// models. Requests go to the daily Cloud Code host unless the account uses
// the GCP terms of service with a real project (the placeholder project
// "aicode-consumers" counts as none), which uses the production host; the
// QUOSPARR_DEV_GEMINI_CLOUDCODE_URL environment variable overrides both. A
// 401 is retried once after a forced token refresh; a 403 carrying
// VALIDATION_REQUIRED, SUBSCRIPTION_REQUIRED or a validation_url is its own
// error, and the link is kept in the cached snapshot. A 429 delays scheduled
// reads of that account (Retry-After, else 5 minutes doubling to an hour).
// Manual reads return the server result during the wait. A successful read
// clears backoff for that account. The tier is paidTier.id, else
// currentTier.id: "ultra" in it is Ultra, "pro" is Pro, anything else Free,
// nothing Unknown.
//
// Quota summary requests identify the desktop subclient as
// "antigravity/hub/<version>". Cloud Code filters the returned quota pools
// by this identity; omitting "hub" can hide the independent Gemini 4 Argon
// pool of Pro accounts. Pools follow the service response; accounts with a
// shared Gemini pool do not get a synthetic Argon bucket.
//
// # Local sessions
//
// SessionScanner reads the conversations of the desktop App
// (~/.gemini/antigravity), of agy (~/.gemini/antigravity-cli) and of ACP
// clients (~/.gemini/antigravity-acp and the Antigravity profiles of T3
// Code): titles and times from conversation_summaries.db, token usage from
// each conversations/<id>.db, always from a private temporary copy so the
// live databases and their WAL are never opened. Encrypted .pb conversations
// are counted as unreadable. DeleteManaged is the only writer. It never
// touches the data of an ACP client, whose sessions are listed as read-only:
// whether such a client runs cannot be told. For the App and agy it runs
// only while every touched client is stopped, backs up each summaries
// database it edits first, moves the conversation files to the system Trash,
// and removes the rows of the conversations whose files all moved.
// RunningClients tells the App (an "Antigravity" executable) from agy, so
// the caller can say which client owns a data root (SessionClientOf).
// ScanCache weighs each call's whole prompt against its cache reads.
//
// # MCP
//
// The App and agy share <GeminiHome>/config/mcp_config.json; the Store
// methods read and write it through package mcp, serialized among
// themselves, with backups in <Quosparr data>/backups.
package gemini
