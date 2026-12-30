# Security

Report a hole privately: on this repository's page on GitHub open the **Security** tab and press **Report a vulnerability**. Only the maintainer sees it. Please don't open an issue for it.

Say what you did, what happened, on which system, and on which commit or version. Leave out passwords, keys and data that isn't yours.

## What counts

- a way around what a package promises to enforce, such as authentication, allowed hosts or rate limits
- internal errors that reach a client although the package says it hides them
- data that is lost or mixed up although a transaction was reported as done
- a request or message that crashes a service or makes its memory grow without end

Not in scope: a service's own code, and holes in a dependency that this module doesn't reach. For the latter, tell the dependency's authors.

If you aren't sure, report it. If it belongs to another repository of the project, it is moved there.

## What to expect

This is a personal project. Every report is read, but there is no promised time for an answer or a fix, and no reward. Only the newest commit of the `master` branch gets fixes.
