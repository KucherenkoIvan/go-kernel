// Package ddd has the few types that business code needs to stay free of
// databases, servers and clocks. It imports only the standard library, so
// business code can import it and nothing else.
//
// It follows domain-driven design. An aggregate is a business object, such as
// an order, that checks its own rules and changes only by its methods. A use
// case is a function that does one thing the application is asked for: it
// loads an aggregate, calls it and saves it. What a use case needs from
// outside it names as an interface, a port. The package has these ports and
// the parts of an aggregate:
//
//   - [TxManager] runs a function in a transaction, and [Transaction] is the
//     token that the function passes on to what stores data;
//   - [Clock] tells the time and [IDGenerator] makes ids, so that a test can
//     decide both. [SystemClock] and [UUIDv7Generator] are the real ones;
//   - [Event] is a fact that happened, such as "order paid", and an aggregate
//     collects its events in an [EventRecorder];
//   - [DomainError] marks an error as an expected answer of the business, such
//     as "coupon exhausted", and not a failure.
//
// Packages postgres and sqlite of this module implement TxManager, package
// events delivers events, and packages httpapi and grpckit send a domain error
// to the client by its code and hide every other error. Package dddtest has
// stand-ins for tests. An application that only stores and lists records gains
// little from any of this.
//
// The functions may be called from several goroutines, and so may SystemClock
// and UUIDv7Generator. An aggregate with its EventRecorder, and a transaction's
// token, belong to one goroutine at a time. The zero values of EventRecorder,
// SystemClock and UUIDv7Generator are ready for use.
//
// The module is at v0: a minor version may change this API.
package ddd
