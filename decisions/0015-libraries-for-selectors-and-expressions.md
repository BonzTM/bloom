# 0015. Two libraries for the selectors and expressions of site definitions

- **Status:** Accepted
- **Date:** 2027-01-01
- **Owner:** BonzTM

## Context

A site definition of [spec 0007](../specs/0007-sites-without-an-api.md) finds values in web pages with
CSS selectors, and changes them with regular expressions in the syntax of .NET. The standard
library has neither. Its `regexp` package refuses 38 of the 577 public definitions, because they look
around or use other syntax that it leaves out on purpose
([the research](../docs/research/indexers-and-download-clients.md#2-the-definition-set)).

Such an expression can try the same text in more ways than any time allows. So the library must be
able to stop.

## Decision

We use `github.com/andybalholm/cascadia` for selectors and `github.com/dlclark/regexp2/v2` for
expressions. Only packages below `internal/indexer` may import them. Every expression gets a limit of
1 second for each match, 50 levels, and the limit of the library for the memory of a match.
Expressions of Bloom itself stay with `regexp`.

| Question of the handbook | cascadia | regexp2 |
|---|---|---|
| What does the standard library lack? | CSS selectors | look-around, and the .NET syntax of the files |
| Last release, maintainer, advisories | v1.3.5 of 2026-09-04, one maintainer, `govulncheck` finds nothing | v2.19.0 of 2026-12-28, one maintainer, `govulncheck` finds nothing |
| License and added modules | BSD-2-Clause. It brings `golang.org/x/net/html` into the program; the module was already in `go.sum` | MIT, no other module. The module was already there for the linter |
| How to remove it? | replace one function in `selector.go`, and the matching in later parts | replace `compileExpression` in `filter.go` |
| Global state, reflection, own context? | none | one shared clock for the time limits, which stops when nothing uses it. No context: the limit is a duration |

Both are pure Go.

We take v2.19.0 and not v2.20.0, because v2.20.0 was a few hours old on the day of this decision.

## Consequences

- **Good:** the files mean in Bloom what their authors tested.
- **Good:** an expression without end stops after 1 second, and its work ends with it.
- **Bad:** the limit counts for one match and not for a whole answer. The code that applies filters to
  an answer must add the limit of spec 0007: 1 second and 10 MiB for each answer.
- **Bad:** cascadia has no time limit. Length and depth of a selector are limited here, and the size of
  a page must be limited where pages are read.
- **Bad:** regexp2 v2 is young and changes often. Before a new version is
  taken, count the public definitions again (SD-2 of spec 0007).
- **Review when:** one of them has no release for a year, or an advisory stays open for 30 days.

## Alternatives

- **The `regexp` package with rewritten expressions.** Rejected: look-around cannot be rewritten in
  general, and a wrong rewrite gives wrong titles.
- **regexp2 v1.** Rejected: it has the time limit, but no limit for depth or memory of a match.
- **goquery.** Rejected: it uses cascadia itself, and adds an interface that Bloom does not need.
- **An own parser for selectors.** Rejected: pages need most of CSS, and the library is small.
