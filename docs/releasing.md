# Releasing

`.github/workflows/image.yml` builds and publishes `ghcr.io/bonztm/bloom`. It publishes
images and deploys nothing.

```mermaid
flowchart LR
    push["Merge to main<br/>or version tag"] --> ci["CI: verify and<br/>PostgreSQL tests"]
    ci --> build["Build a<br/>candidate image"]
    build --> test["Test it<br/>by digest"]
    test --> promote["Tag the<br/>same digest"]

    classDef step fill:#1e3a5f,stroke:#60a5fa,color:#ffffff
    classDef good fill:#14532d,stroke:#4ade80,color:#ffffff
    class push,ci,build,test step
    class promote good
```

## Tags

| Source | Fixed tags | Moving tags |
|---|---|---|
| merge to `main` | `main-<commit>` | `main` |
| `v1.2.3` | `v1.2.3`, `1.2.3` | `1.2` and `latest`, only when newer |
| `v1.2.3-rc.1` | that exact version | none |

Moving tags never go backwards. A run again for an older commit leaves `main` as it is.

## Several changes at once

- **Merges to `main`:** one run builds, and at most one waits. A newer merge takes the place of the one that
  waits, and GitHub shows that run as canceled. So the image of `main` is the newest state, and a commit in
  between can have no `main-<commit>` image. To get one, run its workflow again while no other run waits:
  it takes the place of a waiting one too, also when that is newer. A run that has begun is never cut off.
- **Version tags:** each one is built, and no merge or other tag takes its place. Its run does not wait
  for those of `main`.
- **Moving the tags:** one run at a time, for `main` and all versions together.

## Publish a version

1. Move the `Unreleased` entries of the [changelog](../CHANGELOG.md) under the version.
2. Push a tag such as `v1.2.3` on a commit of `main`.
3. Wait for the workflow, and check that the image pulls without a login.

An invalid tag stops the workflow before it publishes.

## Proof of origin

Each image has an SBOM. In a public repository, it also has signed provenance, which the
workflow checks before it promotes or reuses an image.

An image from the time when the repository was private has no provenance, so a new run for
that commit refuses to reuse it. Delete that package version once and run again.

## Cleanup

`.github/workflows/image-cleanup.yml` runs weekly. It deletes images older than 7 days
that have only `candidate-` tags.
