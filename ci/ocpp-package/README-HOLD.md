# OCPP 2.0.0 native packages (review only)
Exact production source 5df27f36ff1925394ab67f7bd8db2d1144604028 /
tree 292539f7e7e1f955e66733a6e09dddbbdfb5c8d4. Former owner runtime
62e3bb6 has actual synthetic stock acceptance; no runtime/model/fixture change
in release metadata/packaging. The earlier stock workflow is pinned to the
old tested head, avoiding duplicate source-build stock work.

This normal same-repository draft PR2 workflow builds native AMD64 and ARM64 on
GitHub-hosted Linux runners, pins exact source, two content-addressed base
indexes/children/configs, candidate UID65534:65534 and package closure.
Checks exact 63 source-derived notice/license/schema files, including 24
unaltered original OCA protocol JSON schemas, source manifest (60 lines), and
actual builder Go notices (11 in current local Go fixture; runtime count
derived and independently compared to original builder paths).
Actual runtime and builder app and copied notices must match; OCI and Docker
metadata, each layer/blob, ELF architecture and rootless config must match.
No remote registry write, formal signer, installation catalog, market or
external device. Artifact retention 14 days. Local checks are not stock tests.

After both native package artifacts exist, only one further authorized
test-only stock revision should point to the exact reviewed AMD64 run/artifact
and ZIP/evidence/tar/config/tag/app/license hashes. That later workflow will
reuse the original isolated owner/bridge lifecycle with the exact archive
loaded, no candidate rebuild; the package workflow must then be head-pinned
to this package test revision so it will not repeat. Never run from the
default HOLD pins. Do not fabricate artifact IDs or digests.
