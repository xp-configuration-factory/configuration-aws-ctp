package main

import (
	"testing"

	"github.com/google/go-cmp/cmp"
)

// UXP's controller restarts whenever the role in the values of its release
// changes, so the role must not go while the EKS doesn't report the cluster.
func TestBackupRoleInUXPValues(t *testing.T) {
	const known = "arn:aws:iam::123456789012:role/my-ctp-backup-irsa"
	release := func(arn string) observations {
		o := settled()
		o[keyUXPRelease]["spec"] = obj{"forProvider": obj{"values": obj{"upbound": obj{"manager": obj{
			"customAnnotations": obj{"eks.amazonaws.com/role-arn": arn},
		}}}}}
		return o
	}
	off := with(everything(), obj{"backup": obj{"enabled": "no"}})
	cases := map[string]struct {
		parameters obj
		observed   observations
		want       any
	}{
		"NothingObserved":      {everything(), nil, nil},
		"ClusterKnown":         {everything(), settled(), known},
		"BeforeUXPIsInstalled": {everything(), settled().but(keyUXPRelease, nil), known},
		"ClusterUnknown":       {everything(), settled().but(keyCluster, obj{}), nil},
		"ClusterGone":          {everything(), release("arn:kept").but(keyCluster, obj{}), "arn:kept"},
		"ClusterWins":          {everything(), release("arn:kept"), known},
		"BackupOff":            {off, release("arn:kept"), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: tc.observed})
			var want any
			if tc.want != nil {
				want = obj{"eks.amazonaws.com/role-arn": tc.want}
			}
			got := at(rsp, keyUXPRelease, "spec", "forProvider", "values", "upbound", "manager", "customAnnotations")
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("customAnnotations of the controller (-want +got):\n%s", diff)
			}
		})
	}
}
