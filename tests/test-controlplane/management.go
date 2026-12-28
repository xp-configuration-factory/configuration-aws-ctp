package main

// managementMode and naming.
func managementCases() []testCase {
	return []testCase{
		// Provision becomes the policies without Delete, and reaches the composed Network and EKS.
		{
			name: "management-mode-provision",
			xr:   xr(obj{"managementMode": "Provision"}),
			expected: list{
				expect(networkType, "test-cp", parameters(policies(provisionPolicies))),
				expect(eksType, "test-cp", parameters(policies(provisionPolicies))),
				// Everything is left behind: the mode reaches the Helm releases too.
				expect(releaseType, "test-cp-uxp", policies(provisionPolicies)),
				expect(releaseType, "test-cp-certmanager", policies(provisionPolicies)),
			},
		},

		// ObserveOnly makes no changes, also not to the two resources whose policies are fixed otherwise: the backup
		// bucket (tagged on every reconcile) and the Knative operator (installed if missing).
		{
			name: "management-mode-observe-only-pins-fixed-policies",
			xr: xr(obj{
				"managementMode": "ObserveOnly",
				"backup":         backupOn,
				"knative":        obj{"enabled": "yes"},
			}),
			expected: list{
				expect(bucketType, "test-cp-backup-bucket",
					merge(policies(observePolicies), forProvider(obj{"region": "us-east-1"}))),
				expect(networkType, "test-cp", parameters(policies(observePolicies))),
				expect(eksType, "test-cp", parameters(policies(observePolicies))),
				expect(releaseType, "test-cp-uxp", policies(observePolicies)),
				expect(releaseType, "test-cp-knative-operator", policies(observePolicies)),
			},
		},

		// Deprovision pushes no Update, and the bucket is never deleted. Create stays, as for every resource under
		// Deprovision, so that a missing bucket doesn't keep the XR from Ready.
		{
			name: "management-mode-deprovision-never-updates-backup-bucket",
			xr:   xr(obj{"managementMode": "Deprovision", "backup": backupOn}),
			expected: list{
				expect(bucketType, "test-cp-backup-bucket",
					merge(policies(list{"Observe", "Create"}), forProvider(obj{"region": "us-east-1"}))),
				expect(networkType, "test-cp", parameters(policies(deprovisionPolicies))),
				expect(eksType, "test-cp", parameters(policies(deprovisionPolicies))),
				expect(releaseType, "test-cp-uxp", policies(deprovisionPolicies)),
			},
		},

		// Deterministic naming is handed on to the EKS, which makes the cluster, the three IAM roles and the node group
		// importable by name, without a query of AWS.
		{
			name:     "naming-deterministic-forwarded",
			xr:       xr(obj{"naming": "Deterministic"}),
			expected: list{expect(eksType, "test-cp", parameters(obj{"naming": "Deterministic"}))},
		},
	}
}
