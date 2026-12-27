# archcheck

A command that says where the code of a service leaves the [architecture docs](../docs/architecture/1-service-structure.md), one line for each place, for `make lint`:

```
$ go run github.com/KucherenkoIvan/go-kernel/archcheck/cmd/archcheck@v0.2.0
internal/features/orders/adapters/storage/orders.go:41: domain-error-in-adapter: Orders.Save makes a domain error, by internal/features/orders/domain.ConflictError
$ archcheck -why domain-error-in-adapter
An adapter has error types of its own; it never makes a domain error.

https://github.com/KucherenkoIvan/go-kernel/blob/master/docs/architecture/4-infrastructure-layer.md
```

It runs in the folder of `go.mod` and exits with 0 when there is nothing to say, 1 after findings, and 2 when it couldn't check. It reads the types of the code for Linux, macOS and Windows, and holds to the rules what the programs under `cmd/` or in the root link and every package in a layer. Tests and generated files are left out. It takes a second or two, but the first run has the dependencies compiled for the three systems, which `go vet` for each needs as well.

It is a module of its own, so that nobody who imports the kernel gets its dependencies. It has the layout it asks for, and `make lint` runs it on itself.

## Rules

Each comes from a sentence of the docs, which `-why <rule>` prints.

| Rule | Finds |
|---|---|
| `package-outside-layers` | a package that is in none of the layers |
| `feature-imports` | an import of another feature |
| `domain-imports`, `application-imports`, `adapter-imports`, `shared-imports` | an import that the package's layer doesn't allow; to an adapter that is another adapter |
| `domain-clock`, `domain-id` | a domain that asks for the time, or makes an id, itself |
| `domain-error-plain` | an error of the domain without `ddd.DomainError` |
| `domain-error-elsewhere` | a domain error declared in the application |
| `domain-error-in-adapter` | an adapter that makes a domain error, or returns a variable that holds one, instead of an error of its own |
| `invariant-outside-domain` | a use-case or a program that looks at the state of an aggregate or an entity and makes a domain error of it |
| `aggregate-exported-state`, `aggregate-too-long`, `aggregate-holds-aggregate` | an aggregate with exported fields, with over 300 lines, or with another one in its state |
| `event-not-recorded` | an event that no aggregate made |
| `event-unhandled` | an event without a handler, unless events leave the process |
| `logic-reaches-host` | logic that uses files, the network, a database, other programs or system calls |
| `port-elsewhere` | a port that isn't in `application/ports` |
| `use-case-without-kind` | a use-case whose name doesn't end in `Command`, `Query`, `Policy` or `Projector` |
| `command-without-aggregate` | a command that works with no aggregate and calls no `...Gateway` |
| `query-uses-aggregate`, `query-changes-state` | a query that works on an aggregate or an entity (values are fine), or changes something |
| `policy-without-command`, `reaction-without-event` | a policy that calls no command, a policy or projector that takes no event |
| `projector-beyond-read-models` | a projector that calls a command or works on an aggregate |
| `logic-imports-adapter` | a package outside the layers that owns a port and imports what meets it |
| `port-bound-outside-root` | a port that gets its adapter anywhere but in a composition root |
| `entry-past-use-cases` | a handler that calls a port, or a program's function that does its work with packages outside the layers |
| `exception-unneeded` | an exception that nothing needs any more, that has no reason, or whose word or place is wrong |

An aggregate is what embeds `ddd.EventRecorder` or what a `...Repository` saves. A port is an interface of the application, or of a package outside the layers. A feature is a folder that holds `domain` or `application`, wherever it is, and the package of that folder is its composition root.

An exception to a rule is a comment with a reason, at the place or above the `package` clause: see the guide.

Guide: [docs/guides/archcheck.md](../docs/guides/archcheck.md)
