---
status: proposed
---

# Introduce v1alpha2 with a conversion webhook, serve both versions

Adding the Deployed Image Policy with a `Rollback` default would silently
change behavior for existing pools, which have always done `Redeploy`. We
bump all CRDs to `v1alpha2` (hub and storage version) and keep `v1alpha1`
served, with a conversion webhook in the manager: objects without the field
converting up from `v1alpha1` get `Redeploy`, new `v1alpha2` objects default
to `Rollback`. Both versions are served because a product already depends on
`v1alpha1`, and more breaking changes are expected before beta (ARM,
composefs), so the webhook will be reused.

## Considered Options

- Default `Rollback` on `v1alpha1`: silent behavior change on upgrade.
- Default `Redeploy`: wrong default for composefs.
- Controller stamps the value once on existing pools, no version bump: no
  certificates, but relies on a heuristic to tell old from new pools and
  every future breaking change would need its own migration.
- `None` conversion with controller-side migration: CRD defaults apply on
  read before the controller can act, and `v1alpha1` writes prune the new
  field.
- Stop serving `v1alpha1` immediately: allowed for alpha, but breaks the
  existing product, GitOps manifests and old daemons during upgrade.

## Consequences

- Conversion must be lossless (Kubernetes deprecation policy rule #2):
  `v1alpha2`-only fields are stored in annotations when served as
  `v1alpha1` and restored on the way back.
- Old pools and pools written through `v1alpha1` get `Redeploy`; the
  `Rollback` default is reached only through `v1alpha2`.
- The webhook is on the read path of every `v1alpha1` client, and the
  operator drains nodes, possibly its own. The manager runs 2 replicas
  with a PDB (`minAvailable: 1`) and soft anti-affinity; leader election
  keeps one active reconciler while all replicas serve conversion.
- `v1alpha2` becomes the storage version immediately; downgrade is not
  supported. No storage migration runs at first: the webhook converts
  objects still stored as `v1alpha1` on read, and status writes re-encode
  pools and nodes. Rewriting the remaining objects is part of removing
  `v1alpha1`.
- `v1alpha1` is removed later following the CRD versioning guide: migrate
  clients, `served: false`, clear `status.storedVersions`, drop it.
