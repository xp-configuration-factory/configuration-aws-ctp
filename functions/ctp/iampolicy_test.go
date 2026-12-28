package main

import (
	"os"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/crossplane/function-sdk-go/resource"
)

// The documents in testdata are what live roles and policies have. Any other
// string, also one that means the same, is an update of all of them.
func TestIAMDocuments(t *testing.T) {
	rsp := run(t, everything(), options{observed: settled()})
	for key, field := range map[resource.Name]string{
		keyLBControllerRole:   "assumeRolePolicy",
		keyLBControllerPolicy: "policy",
		keyBackupRole:         "assumeRolePolicy",
		keyBackupPolicy:       "policy",
	} {
		t.Run(string(key), func(t *testing.T) {
			want, err := os.ReadFile("testdata/" + string(key) + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(string(want), at(rsp, key, "spec", "forProvider", field)); diff != "" {
				t.Errorf("document (-want +got):\n%s", diff)
			}
		})
	}
}
