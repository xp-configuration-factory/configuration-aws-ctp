# reconcile

Reconciles every `controlplanes/*.yaml` whose `managementMode` is `Provision` or
`ObserveOnly`: created/imported/updated, then orphaned on teardown. Driven by
`.github/workflows/provision.yaml`; see `controlplanes/README.md` to run it
locally.

`main.go` is the same as in `../decommission`, except for the constant
`decommission`: change both. `go test .` checks which files it selects and needs
no credentials.

Not part of PR CI - it provisions real AWS infrastructure.
