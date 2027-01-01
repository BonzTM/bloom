# 0016. Site definitions are data that Bloom downloads

- **Status:** Accepted
- **Date:** 2027-01-01
- **Owner:** BonzTM

## Context

Most torrent sites have no API. [Spec 0007](../specs/0007-sites-without-an-api.md) supports them with
definition files: text that says how to sign in, search, and read the answers of one site. A public
repository has 577 of them. Its license is not declared, and sites change so often that the files
change every day ([the research](../docs/research/indexers-and-download-clients.md#2-the-definition-set)).

A definition decides where a login goes and how an answer is read. It comes from people whom the
operator does not know. So it is input from outside, and it can be hostile.

## Decision

Bloom downloads definitions while it runs, and treats them as untrusted data.

1. Nothing of a set is in the repository, in a fixture, or in the image. Tests use definitions that
   are written for Bloom. CI downloads one fixed version of the public set, checks its SHA-256, and
   counts how much of it Bloom reads.
2. Reading and running are separate. `internal/indexer/definition` checks a whole file and returns
   typed values, in which each template, selector, and expression is already parsed. It makes no
   call and runs nothing. What it does not know, it refuses, with the line and a reason.
3. A file has limits before anything looks at its meaning: 256 KB, 20 levels, and no aliases.
   Each template, selector, and expression has its own limits of length and depth.
4. The template language has no way to run without end. It is a small language of its own and not the
   one of Go, because the files use names and texts that Go refuses.
5. The address rules of spec 0004 hold for every address that a definition names. A definition
   cannot widen them.

## Consequences

- **Good:** a changed site works again after the next download, without a release of Bloom.
- **Good:** the license of the set stays a matter between its source and the operator. Bloom shows it
  as "not declared".
- **Good:** an unknown instruction is found when the set is loaded, and not in the middle of a search.
- **Bad:** without a download there are no sites of this kind. Sites with an API do not need one.
- **Bad:** a new instruction in the format makes the files that use it unusable until Bloom knows it.
  The list of sites says so for each one.
- **Bad:** the report of CI needs a foreign server the first time. It is not a required check, and it
  uses a cached copy after that. Spec 0007 makes it a requirement with its pull request number 8.
- **Review when:** the source declares a license that allows copies, or the format changes its version.

Rollback is an older image. It ignores the tables that later parts of spec 0007 add.

## Proof

`TestSD6HostileFilesAreRefused` and `TestSD2UnknownPartsAreRefusedWithAReason` cover the limits and the
refusals. `make definitions-report` prints the count.

## Alternatives

- **Definitions in the repository or the image.** Rejected: the license does not allow it, and each
  change of a site would need a release.
- **Each site in Go code.** Rejected for these sites: it is 577 times the work, and it breaks as
  often. Sites that no definition can describe do get their own code.
- **Read leniently and skip what is unknown.** Rejected: a skipped filter gives wrong titles or sizes,
  and nobody sees why.
- **Run a definition in a separate process.** Rejected for now: the language has no loops, files, or
  commands, and the limits are easier to prove inside one process.
