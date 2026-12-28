# k8gb bootstrap nudge composition tests

Renders `apis/ctp/composition.yaml` with k8gb on and asserts the Object that observes k8gb's zone, the Object of the
nudge Service and their Usages, per `managementMode` ("Bootstrap nudge" in the repository's README says what they are
for). `cases.go` has one entry per case, `fixtures.go` what they share; `main.go` prints them as CompositionTests in an
`items` array. Run them with `up test run tests/test-k8gb-nudge`.
