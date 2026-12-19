# humble-cli local patch

`0001-fix-api-resolve-partial-signedUrls-maps-via-per-prod.patch` fixes the
hole that blocked the 2026-12-19 bulk download against upstream
`smbl64/humble-cli` v2 (commit `8980443`).

## What breaks without it

Humble's bundle page embeds per-product `signedUrls` maps. They are sometimes
incomplete: a product lists files whose signed entry is absent. humble-cli
only consults its per-product fallback when the map is entirely empty
(`internal/api/humble.go`, `len(signedByKey) == 0`). A missing entry leaves
the relative filename as the download URL, and the next HTTP step fails:

    Error: download failed: failed to get content length:
    Get "humandiastrophism.cbz": unsupported protocol scheme ""

Because the failure is returned as an error, the tool aborts the rest of the
bundle. Which files are affected varies per page render, so re-running alone
converges slowly and unreliably (one run added zero files for the largest
bundle).

## What the patch does

1. Per-file fallback: when the page map is partial, humble-cli calls the
   existing `productSignedURLs` fallback (product page, then the
   `getSignedUrlsForEntitlements` server action) once for that product and
   merges the result. Newly resolved files download normally.
2. Skip instead of abort: a file whose URL is still relative after the
   fallback is skipped with `Skipping '<product>' (<file>): no signed URL
   offered`. The rest of the bundle continues. Re-running picks skipped
   files up when a later render carries their signature.
3. Tests: `internal/api/humble_test.go` gained
   `TestBundleFromItemResolvesPartialPageMapViaFallback` and
   `TestBundleFromItemLeavesRelativeWhenFallbackEmpty` (RED before the
   change, GREEN after; full suite `go test ./...` green).

## Build and install

    git clone https://github.com/smbl64/humble-cli /tmp/humble-cli && cd /tmp/humble-cli
    git checkout 8980443
    git am <this-file>
    go install ./cmd/humble-cli

Upstream: file as an issue/PR against smbl64/humble-cli; reference the repro:
any library bundle page served with a partial `signedUrls` map (observed
2026-12-19 on "Humble Comic Bundle: Image Comics in the '10s").
