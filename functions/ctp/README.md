# ctp

The composition function of `ControlPlane`. Both compositions run it: `apis/ctp/composition.yaml` once, and
`apis/ctp/composition-import.yaml` twice.

- **Compose** (no `input`): builds the resources of the control plane and the XR's status.
- **`ImportFilters`** (the `kind` of the step's `input`): builds nothing. It derives the filters for the AWS queries from
  `spec.parameters.id` and leaves them in the context, under `import.filters`. The queries leave their results beside them, and
  the later run in the same pipeline takes the external names from there.

## Where things are

| File | What it does |
|---|---|
| `fn.go` | reads the request, composes, writes the response; the only file that knows the response |
| `input.go`, `params.go` | everything a run needs, read once: the parameters and what the observed resources report |
| `compose.go` | the components, the decorators, and how they are run |
| `names.go` | composition resource name, kind and `metadata.name` of every resource |
| `network.go`, `cluster.go`, `uxp.go`, `certmanager.go` | what every control plane has |
| `backup.go`, `backupaccess.go`, `restore.go`, `license.go`, `licenseguard.go`, `podautoscaler.go`, `knative.go`, `runtimeconfig.go` | the options of UXP |
| `loadbalancercontroller.go`, `envoygateway.go`, `k8gb.go`, `argocd.go` | the add-ons that serve traffic, and what they share |
| `iam.go`, `iampolicy.go`, `lb-controller-policy.json` | the IAM resources and their documents |
| `imports.go`, `importfilters.go` | finding the AWS resources that an earlier control plane left behind |
| `managementpolicies.go`, `usages.go` | the rules for all resources: `managementMode`, and the order of deletion |
| `charts.go` | the versions of the Helm charts |
| `status.go` | the XR's status |

A component depends only on the input, never on another component, so the order they are listed in doesn't matter.

## Changing it

- A new resource needs an entry in `names.go`. Another composition resource name or `metadata.name` for an existing one deletes
  the live resource and creates a new one.
- A resource that waits for something goes through `gate` (`compose.go`), which holds back only its first creation. One that is
  there stays when the gate closes again, because Crossplane deletes what the function leaves out. What it needs from a status
  that is gone, it takes from its own observed spec. Only the user's switch removes it.
- The provider can't change the bucket of a `Bucket`. When `backup.location` changes, `backup-bucket` is left out, so that
  Crossplane deletes it, and then composed again for the new bucket (`backup.go`). That never deletes the old bucket, which has
  backups: a `Bucket` with `Delete` in its policies, from an earlier version, first loses it. In mode `Deprovision` the `Bucket`
  stays for the old bucket, because a new one would only be left behind. Without a location the backup stays in the bucket that
  is there, and in the region of that bucket (`readBucket` in `input.go`).
- The IAM documents have to stay the same strings, byte for byte. Another string is an update of every existing role and policy.
- Nothing may change from one run to the next while nothing else does. Crossplane runs the function again when a composed resource
  changes, so a timestamp would keep it running for ever. The one exception is the nudge for k8gb, in steps of two minutes.
- `lb-controller-policy.json` belongs to the version of the AWS Load Balancer Controller chart. They change together.

## Testing

`up project build` in the root of the project writes the Go models that the function imports. Then:

```bash
go test ./...                      # here
up test run "tests/test-*"         # in the root: the rendered compositions
```
