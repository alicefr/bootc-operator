# Bootc Operator

Kubernetes operator that rolls out bootc OS images to pools of nodes.

## Language

### Deployed image policy

**Deployed Image Policy**:
Pool-level choice of how a node returns to an image it already has
deployed (e.g. the previous image after a revert of the pool spec).
_Avoid_: rollback strategy, redeploy mode

**Rollback**:
Deployed Image Policy that boots the existing previous deployment again
(`bootc rollback`). Default for pools created through `v1alpha2`.
_Avoid_: revert

**Redeploy**:
Deployed Image Policy that creates a fresh deployment of the already
deployed image (`bootc switch`). Behavior of every pool before the
policy existed; assigned to pools migrated from `v1alpha1`.
_Avoid_: re-switch
