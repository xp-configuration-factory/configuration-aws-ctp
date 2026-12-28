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
	noRestore := with(everything(), obj{"backup": obj{"enabled": "yes", "location": "arn:aws:s3:::my-ctp-backups"}})
	for file, tc := range map[string]struct {
		parameters obj
		key        resource.Name
		field      string
	}{
		"lb-controller-role":            {everything(), keyLBControllerRole, "assumeRolePolicy"},
		"lb-controller-policy":          {everything(), keyLBControllerPolicy, "policy"},
		"backup-irsa-role":              {everything(), keyBackupRole, "assumeRolePolicy"},
		"backup-s3-policy":              {noRestore, keyBackupPolicy, "policy"},
		"backup-s3-policy-install-from": {everything(), keyBackupPolicy, "policy"},
	} {
		t.Run(file, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: settled()})
			want, err := os.ReadFile("testdata/" + file + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(string(want), at(rsp, tc.key, "spec", "forProvider", tc.field)); diff != "" {
				t.Errorf("document (-want +got):\n%s", diff)
			}
		})
	}
}
