package domain

// Rule is a sentence of the kernel's docs that code can break.
type Rule struct{ Name, Sentence, Page string }

const (
	outsideLayers      = "package-outside-layers"
	featureImports     = "feature-imports"
	domainImports      = "domain-imports"
	applicationImports = "application-imports"
	adapterImports     = "adapter-imports"
	sharedImports      = "shared-imports"

	domainClock      = "domain-clock"
	domainID         = "domain-id"
	plainError       = "domain-error-plain"
	errorElsewhere   = "domain-error-elsewhere"
	exportedState    = "aggregate-exported-state"
	tooLong          = "aggregate-too-long"
	holdsAggregate   = "aggregate-holds-aggregate"
	invariantOutside = "invariant-outside-domain"
	errorInAdapter   = "domain-error-in-adapter"
	eventNotRecorded = "event-not-recorded"

	logicReachesHost = "logic-reaches-host"
	portElsewhere    = "port-elsewhere"
	useCaseNoKind    = "use-case-without-kind"
	commandAlone     = "command-without-aggregate"
	queryAggregate   = "query-uses-aggregate"
	queryChanges     = "query-changes-state"
	policyIdle       = "policy-without-command"
	projectorActs    = "projector-beyond-read-models"
	reactsToNothing  = "reaction-without-event"
	eventUnhandled   = "event-unhandled"

	importsAdapter    = "logic-imports-adapter"
	boundOutside      = "port-bound-outside-root"
	entryPastUseCases = "entry-past-use-cases"

	unneeded = "exception-unneeded"
)

const (
	servicePage     = "docs/architecture/1-service-structure.md"
	domainPage      = "docs/architecture/2-domain-layer.md"
	applicationPage = "docs/architecture/3-application-layer.md"
	adaptersPage    = "docs/architecture/4-infrastructure-layer.md"
	guide           = "docs/guides/archcheck.md"
)

// Rules are all of them, with the sentence word for word.
var Rules = []Rule{
	{outsideLayers, "All backend services follow a single top-level structure:", servicePage},
	{featureImports, "`features/` may import from `shared/`, but **NOT from other features**", servicePage},
	{domainImports, "Domain imports only stdlib, `ddd`, and `shared/domain/`", domainPage},
	{applicationImports, "Imports from `domain/`, `shared/domain/`, `shared/ports/`. Does **NOT** import from `shared/infra/`.", applicationPage},
	{adapterImports, "Imports from all layers (`domain/`, `application/`, `shared/*`).", adaptersPage},
	{sharedImports, "`shared/` imports neither from `cmd/` nor from `features/`", servicePage},

	{domainClock, "Never call `time.Now()` in domain — accept time as an argument or use the `Clock` port for testability", domainPage},
	{domainID, "Generate ids in the application layer (`IDGenerator`) and pass into `NewXxx()`", domainPage},
	{plainError, "Business errors as plain `errors.New` / `fmt.Errorf`", domainPage},
	{errorElsewhere, "errors.go                  # business errors", domainPage},
	{exportedState, "State lives in unexported fields", domainPage},
	{tooLong, "Huge aggregate (>300 lines)", domainPage},
	{holdsAggregate, "An aggregate cannot reference another aggregate directly — only by id.", domainPage},
	{invariantOutside, "Aggregate methods are the only place where invariants are checked.", domainPage},
	{errorInAdapter, "An adapter has error types of its own; it never makes a domain error.", adaptersPage},
	{eventNotRecorded, "Events are generated in domain via `c.PushEvent(NewXxxEvent(...))` and handled in the application layer via `aggregate.PopEvents()`.", domainPage},

	{logicReachesHost, "The application layer describes *what* it needs, and adapters decide *how* to implement it.", applicationPage},
	{portElsewhere, "ports/                       # abstract interfaces of infrastructure dependencies", servicePage},
	{useCaseNoKind, "Use-cases consist of four kinds of handlers:", applicationPage},
	{commandAlone, "Loads the aggregate from the repository, calls business methods, saves, and publishes events when the feature has any", applicationPage},
	{queryAggregate, "Reads a read-model through a reader, does not use aggregates.", applicationPage},
	{queryChanges, "Does not change state.", applicationPage},
	{policyIdle, "Receives an event, makes a decision, and calls a command.", applicationPage},
	{projectorActs, "a projector works only with read-models.", applicationPage},
	{reactsToNothing, "Async event handling: business logic + command call", applicationPage},
	{eventUnhandled, "Events exist for their consumers: a projector that keeps a read-model, a policy that reacts, another service.", applicationPage},

	{importsAdapter, "The consumer injects the port without knowing about the implementation.", servicePage},
	{boundOutside, "the single place where ports are bound to adapters through constructors.", adaptersPage},
	{entryPastUseCases, "**Handlers/Controllers** — gRPC, HTTP/webhook, the transport layer; calls use-cases.", adaptersPage},

	{unneeded, "An exception that nothing needs any more is a finding too. So is one without a reason, with a word that doesn't exist, or in a place where it means nothing.", guide},
}
