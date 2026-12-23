---
status: proposed
---

# Manage webhook certificates in the manager, not with cert-manager

The conversion webhook needs a serving certificate and a `caBundle` in each
CRD. We use `open-policy-agent/cert-controller` inside the manager instead
of requiring cert-manager, because the existing product does not ship
cert-manager and requiring it would add a cluster component (with its own
CVE stream) and a manual step to every upgrade from v0.2.2. Support for
cert-manager as an optional certificate source may be added later; the
Secret, Service and CRD `clientConfig` stay the same, only the component
that fills the Secret and `caBundle` changes.

## Consequences

- The manager needs RBAC to update our three CRDs and the certificate
  Secret; `list/watch` on CRDs cannot be restricted by name.
- CRD manifests must not contain `caBundle`, so `kubectl apply` and Helm
  never own or reset it.
- The certificate rotation and the conversion server run in a manager of
  their own, started before the operator's manager. A manager starts such
  runnables only after its caches have synced, and the operator's caches
  cannot sync while objects are stored as `v1alpha1` unless a webhook
  answers; in one manager, replicas upgrading from a release that served
  only `v1alpha1` would wait for each other forever.
- The server runs on every replica, so each needs the certificate files in
  its own mount; readiness waits for them.
