// Package eval scores embedding providers on how well they find a memory from a
// reworded query.
package eval

// These pairs were WRITTEN FOR THIS TRIAL (issue #19). They are NOT the recorded
// misses from issue #18: none had been recorded when the trial ran. They were
// written before any model was run on them, and were not changed afterwards to
// suit a result.

// Pair is a memory and a query that should find it.
type Pair struct {
	Memory string
	Query  string
}

// Pairs are modelled on the kind of thing a coding harness saves.
var Pairs = []Pair{
	{"Deploys to production go out on Friday afternoons after the release meeting.", "when do we ship to customers?"},
	{"The user prefers tabs over spaces in Go files.", "which indentation style should I use?"},
	{"Run make check before committing; it lints and tests.", "how do I verify my change is ready?"},
	{"Integration tests need Docker running locally or they fail with connection refused.", "why can't the test suite reach the database container?"},
	{"The staging database is refreshed from a sanitized production copy every Sunday night.", "how stale is the data in the pre-prod environment?"},
	{"Never commit API keys; secrets belong in 1Password.", "where should credentials be stored?"},
	{"The golangci-lint binary in GOPATH is old and panics; install a fresh one into ./bin/tools.", "linter crashes on startup"},
	{"Windows CI needs CGO_CFLAGS pointing at the go-sqlite3 module for sqlite3ext.h.", "header file not found when compiling on the Microsoft runner"},
	{"Pull requests are squash merged, and the title must follow conventional commits.", "what format should the PR name have?"},
	{"The daemon listens only on 127.0.0.1 port 8420.", "can another computer on the network connect to the server?"},
	{"Dana owns the billing service and reviews any change to invoicing.", "who should look at my payment code?"},
	{"The logo uses honey yellow #F2A900 with dark ink #1B1F24.", "what are the brand colours?"},
	{"Homebrew tap and Scoop bucket repositories are still private, so installing needs a GitHub token.", "package manager says it cannot access the repo"},
	{"Feature flags are managed in LaunchDarkly; remove a flag within two weeks of full rollout.", "when should old toggles be cleaned up?"},
	{"The user wants short answers without bulleted summaries at the end.", "how verbose should my replies be?"},
	{"Database migrations must be backwards compatible with the previous release.", "can I drop a column in the same deploy that stops using it?"},
	{"The nightly ETL job times out if the warehouse is resized during the run.", "overnight data load failed"},
	{"Use pnpm, not npm; the lockfile is pnpm-lock.yaml.", "which tool installs the JavaScript dependencies?"},
	{"Customer data must stay in the EU region for GDPR reasons.", "may we replicate user records to a US datacenter?"},
	{"The flaky TestConcurrentWrites failure is a SQLite busy timeout, not a real bug.", "intermittent lock error in the parallel insert test"},
	{"Release tags look like v1.2.3 and pushing one triggers the release workflow.", "how do I publish a new version?"},
	{"The mobile app team freezes API changes the week before app store submission.", "is it safe to modify the endpoints iOS calls right before they submit?"},
	{"Logs are kept for 30 days and then deleted by an hourly cleanup.", "what is the retention period?"},
	{"Do not run git stash in worktrees because the stash stack is shared.", "how should I set work aside temporarily when several checkouts exist?"},
}

// Unanswerable are queries that no memory in Pairs answers. The distance to
// their nearest memory is what a relevance cutoff has to reject.
var Unanswerable = []string{
	"what is the best recipe for sourdough bread?",
	"who won the football match yesterday?",
	"convert 72 degrees fahrenheit to celsius",
	"how do I renew my passport?",
	"what's the weather like in Lisbon?",
	"recommend a science fiction novel",
	"how do I configure Kubernetes autoscaling?",
	"what is our vacation carry-over policy?",
	"which font does the website use?",
	"how is the search index sharded?",
}
