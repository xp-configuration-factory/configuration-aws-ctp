package main

func backupCases() []testCase {
	return []testCase{
		{
			name: "backup-enabled",
			xr:   xr(obj{"backup": backupOn}),
			expected: list{
				expect(bucketType, "test-cp-backup-bucket", forProvider(obj{"region": "us-east-1"})),
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{
					"credentials": obj{"source": "InjectedIdentity"},
				}}})),
				exists(objectType, "test-cp-backup-rbac"),
				expect(objectType, "test-cp-backup-rbac-binding", manifest(obj{
					"kind": "ClusterRoleBinding",
					"subjects": list{obj{
						"kind":      "ServiceAccount",
						"name":      "upbound-controller-manager",
						"namespace": "crossplane-system",
					}},
				})),
			},
		},

		// The bucket is in the region for disaster recovery (bucketRegion), not in the cluster's. The BackupConfig
		// points the S3 client at the bucket's region.
		{
			name: "backup-cross-region",
			xr: xr(obj{"backup": obj{
				"enabled":      "yes",
				"location":     "arn:aws:s3:::my-dr-backup-bucket",
				"bucketRegion": "us-west-2",
			}}),
			expected: list{
				expect(bucketType, "test-cp-backup-bucket", forProvider(obj{"region": "us-west-2"})),
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{
					"config": obj{"region": "us-west-2"},
				}}})),
			},
		},

		{
			name: "with-schedule",
			xr:   xr(obj{"backup": merge(backupOn, obj{"schedule": "@daily"})}),
			expected: list{
				exists(objectType, "test-cp-backup-config"),
				expect(objectType, "test-cp-backup-schedule", manifest(obj{
					"kind": "BackupSchedule",
					"spec": obj{"schedule": "@daily", "configRef": obj{"name": "test-cp-backup"}},
				})),
			},
		},

		// The cluster's OIDC issuer and ARN come from the composed EKS's status.eks.
		{
			name: "backup-uxp-deployed",
			xr:   xr(obj{"backup": backupOn}),
			observed: list{
				observedCluster(obj{
					"clusterArn":    "arn:aws:eks:us-east-1:123456789012:cluster/test-cp-abc12345",
					"oidcIssuerUrl": "https://oidc.eks.us-east-1.amazonaws.com/id/ABC123XYZ",
				}),
				deployedChart("test-cp-uxp", "uxp-release", "crossplane", "oci://xpkg.upbound.io/upbound", "2.2.1-up.1"),
			},
			expected: list{
				expect(objectType, "test-cp-backup-sa", manifest(obj{
					"kind":     "ServiceAccount",
					"metadata": obj{"name": "upbound-controller-manager", "namespace": "crossplane-system"},
				})),
				expect(objectType, "test-cp-controller-restart", manifest(obj{
					"kind":     "Deployment",
					"metadata": obj{"name": "upbound-controller-manager", "namespace": "crossplane-system"},
				})),
			},
		},

		{
			name: "with-install-from",
			xr: xr(obj{
				"nodes": obj{"count": 2, "instanceType": "t3.large"},
				"backup": obj{
					"enabled":     "yes",
					"location":    "arn:aws:s3:::new-cp-bucket",
					"installFrom": obj{"location": "arn:aws:s3:::old-cp-bucket", "name": "old-cp-backup-002"},
				},
			}),
			expected: list{
				exists(bucketType, "test-cp-backup-bucket"),
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{
					"bucket": "new-cp-bucket",
				}}})),
			},
		},
	}
}
