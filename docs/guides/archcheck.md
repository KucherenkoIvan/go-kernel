# archcheck: The Docs as a Lint Step

`archcheck` compares a service's code with the architecture docs and fails the lint where it leaves them. Package readme with all the rules: [`archcheck/README.md`](../../archcheck/README.md).

## In the lint

Pin a version, as for every tool that can fail a build:

```make
ARCHCHECK_VERSION := v0.2.0

lint:
	go run github.com/KucherenkoIvan/go-kernel/archcheck/cmd/archcheck@$(ARCHCHECK_VERSION)
```

A finding names the file, the line, the rule and what is wrong. `archcheck -why <rule>` prints the sentence of the docs behind it.

## Errors, the rule that is met most

The type of an error says whose it is. What an adapter makes is its own; a use-case turns the answer of a port into an error of the domain; an aggregate alone judges its own state:

```go
// adapters/storage: an error of its own
return &LockedError{File: name}

// application/ports: one that a use-case reacts to, beside the port
var ErrChanged = errors.New("somebody else saved it first")

// application/usecases: what the port answered, in words of the domain
if order == nil {
	return &domain.OrderNotFoundError{ID: id}
}
```

`if order.Paid() { return &domain.AlreadyPaidError{} }` in a use-case is a finding: `order.Pay()` has to say that.

## Exceptions

An exception is a comment with a reason. For a single place it goes in the line or above it, and lets through what that rule finds there. That is also how a domain takes a package of another module:

```go
import "example.com/money" //archcheck:ignore domain-imports its amounts are what we count in

//archcheck:ignore entry-past-use-cases it prints a constant text
fmt.Println(texts.Usage())
```

For a whole package it goes above the `package` clause of any file but a test or a generated one, best in `doc.go`. gofmt keeps it at the end of the doc comment, and `go doc` doesn't show it:

```go
// Package proxy moves bytes.
//
//archcheck:ports-only a loop that moves bytes has no aggregates
package proxy
```

- `ports-only` is a package outside the layers, with what is under it. Only the rules about ports and adapters hold there: `logic-imports-adapter`, `port-bound-outside-root`, and `logic-reaches-host` where the package owns a port. A feature under it is held to everything all the same, except for a package with a `ports-only` of its own.
- `domain-may-import` is one package, and nothing under it, that every domain here may import. It needs no other exception, and the application may import it then, too.
- `ignore <rule>` takes back that rule for the package and what is under it. When the package is outside the layers, it stops at a feature under it.

In the module's root an exception is for that package alone.

An exception that nothing needs any more is a finding too. So is one without a reason, with a word that doesn't exist, or in a place where it means nothing.

## What it can't see

- A use-case that makes a domain error counts as judging the aggregate only when the nearest condition reads the aggregate or an entity, or a local variable that was read from one. Through a helper function it goes unnoticed.
- What makes a domain error is a literal, a function that does nothing but return one, a `New...` whose result is its type, and a variable that is returned. Any other function that returns a plain `error` is taken for one that checks something.
- An entity is what an aggregate holds and has an `id` of its own that isn't exported. A value with such a field is taken for one.
- A handler may call a port of `shared/ports` itself, as one that checks who is asking does.
- An event has a handler when some `events.Handler` names it or takes all. When events go through anything but `events.ChannelPublisher`, the rule keeps quiet: the handler may be in another service.
- `fmt.Errorf` with `%w` in the domain passes: whether what it wraps is a domain error isn't known.
- A policy or a projector that takes any struct passes, since an adapter may have made that of another service's event.
- Use-cases are told apart by their names.
- Outside the layers, a package counts as logic when another one meets an interface of its. An interface that is met by logic the package imports is taken for a way in, so a package that imports an adapter with ports of its own goes unnoticed.

## Anti-patterns

| Anti-pattern | The right way |
|-------------|---------------|
| `ports-only` for a package that should be a feature | Give it `domain` and `application`; the comment is for code that has no business rules |
| "legacy" or "for now" as a reason | Say what has to happen before the exception can go |
| An `ignore` for a whole package because of one place | An `ignore` at that place |
| Renaming a type to `...Command` to silence `use-case-without-kind` | Ask what kind of use-case it is; the other rules then hold it to that |
| Pinning `@latest` | A new rule would fail the lint of an old commit |
