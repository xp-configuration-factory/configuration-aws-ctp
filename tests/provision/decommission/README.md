# decommission

Imports and deletes every `controlplanes/*.yaml` whose `managementMode` is
`Deprovision`, cascading the AWS teardown. Run with
`--skip-control-plane-cleanup` and poll until `kubectl get managed -A` is empty;
see `controlplanes/README.md`.

`main.go` is the same as in `../reconcile`, except for the constant
`decommission`: change both. `go test .` checks which files it selects and needs
no credentials.

Not part of PR CI - it destroys real AWS infrastructure.
