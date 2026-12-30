package main

import "slices"

func backupCases() []testCase {
	const roleARN = "arn:aws:iam::123456789012:role/test-cp-backup-irsa"
	// The chart hands customAnnotations on to the ServiceAccount and to the pods of UXP's controller.
	withRole := uxpManagerValues(obj{"metering": uxpMetering, "customAnnotations": roleAnnotation(roleARN)})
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
				// The cluster's ARN isn't known yet, so neither is the role's.
				expect(releaseType, "test-cp-uxp", exactValues(uxpManagerValues(obj{"metering": uxpMetering}))),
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

		// The XRD doesn't ask for a location. Without one nothing is composed that needs the bucket, also not once UXP
		// runs, and a condition says what is missing. The rest of the backup is there.
		{
			name:     "backup-without-location",
			xr:       xr(obj{"backup": obj{"enabled": "yes", "schedule": "@daily"}}),
			observed: uxpWithBackupRole(),
			expected: list{
				expectXR(merge(
					composes(resourceRefs(slices.Concat(smallest, backupWithoutBucket))),
					status(obj{
						"backup":     exact(obj{"enabled": "yes", "roleArn": roleARN}),
						"conditions": list{obj{"type": "Ready"}, locationMissing(nothingBackedUp)},
					}),
				)),
			},
		},

		// A restore needs no location: the policy is for the bucket that it reads, and for no other.
		{
			name: "install-from-without-location",
			xr: xr(obj{"backup": obj{
				"enabled":     "yes",
				"installFrom": installFrom["installFrom"],
			}}),
			observed: append(uxpWithBackupRole(),
				observed(roleAttachmentType, "test-cp-backup-attach", "backup-policy-attachment", ready),
				observed(objectType, "test-cp-backup-source-config", "backup-source-config", ready)),
			expected: list{
				expect(policyType, "test-cp-backup-s3", forProvider(obj{"policy": onlySourceBucketPolicy})),
				expect(objectType, "test-cp-backup-source-config", manifest(exact(sourceConfig).(obj))),
				expect(objectType, "test-cp-backup-restore", manifest(exact(restoreOf("test-cp-backup-source", "old-cp-backup-002")).(obj))),
				expectXR(merge(
					composes(resourceRefs(slices.Concat(smallest, backupWithoutBucket, []ref{
						{policyType, "test-cp-backup-s3"},
						{roleAttachmentType, "test-cp-backup-attach"},
						{objectType, "test-cp-backup-source-config"},
						{objectType, "test-cp-backup-restore"},
					}))),
					conditions(obj{"type": "Ready"}, locationMissing(nothingBackedUp)),
				)),
			},
		},

		// UXP's own Backup, BackupSchedule and Restore objects can run again in the control plane that is restored
		// from a backup that has them.
		{
			name: "with-schedule",
			xr:   xr(obj{"backup": merge(backupOn, obj{"schedule": "@daily"})}),
			expected: list{
				exists(objectType, "test-cp-backup-config"),
				expect(objectType, "test-cp-backup-schedule", manifest(obj{
					"kind": "BackupSchedule",
					"spec": obj{
						"schedule":  "@daily",
						"configRef": obj{"name": "test-cp-backup"},
						"excludedResources": list{
							"backups.admin.uxp.upbound.io",
							"backupschedules.admin.uxp.upbound.io",
							"restores.admin.uxp.upbound.io",
						},
					},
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
				expect(releaseType, "test-cp-uxp", exactValues(withRole)),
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

		// The EKS doesn't report the cluster's ARN for a reconcile. The release keeps the role: without it the chart
		// would restart UXP's controller, and again once the ARN is back.
		{
			name: "backup-cluster-arn-gone",
			xr:   xr(obj{"backup": backupOn}),
			observed: list{
				observedCluster(obj{}),
				observed(releaseType, "test-cp-uxp", "uxp-release", obj{"spec": withRole, "status": deployed}),
			},
			expected: list{expect(releaseType, "test-cp-uxp", exactValues(withRole))},
		},

		// The same with the OIDC issuer still there. The IAM role needs both: without the account its trust policy would
		// name no provider. So on a control plane that has no role yet it waits, and the ServiceAccount that is there keeps
		// the one it has.
		{
			name: "backup-cluster-arn-gone-issuer-known",
			xr:   xr(obj{"backup": backupOn}),
			observed: list{
				observedCluster(obj{"oidcIssuerUrl": "https://oidc.eks.us-east-1.amazonaws.com/id/ABC123XYZ"}),
				observed(releaseType, "test-cp-uxp", "uxp-release", obj{"spec": withRole, "status": deployed}),
				observed(objectType, "test-cp-backup-sa", "backup-sa", nil),
			},
			expected: list{
				expectXR(composes(resourceRefs(slices.Concat(smallest, []ref{
					{bucketType, "test-cp-backup-bucket"},
					{objectType, "test-cp-backup-config"},
					{objectType, "test-cp-backup-rbac"},
					{objectType, "test-cp-backup-rbac-binding"},
					{objectType, "test-cp-backup-sa"},
				})))),
				expect(releaseType, "test-cp-uxp", exactValues(withRole)),
				expect(objectType, "test-cp-backup-sa", manifest(obj{"metadata": obj{"annotations": roleAnnotation(roleARN)}})),
			},
		},

		// Without backups the role goes from the release.
		{
			name: "backup-turned-off",
			xr:   xr(obj{"backup": obj{"enabled": "no"}}),
			observed: list{
				observedCluster(obj{
					"clusterArn":    "arn:aws:eks:us-east-1:123456789012:cluster/test-cp-abc12345",
					"oidcIssuerUrl": "https://oidc.eks.us-east-1.amazonaws.com/id/ABC123XYZ",
				}),
				observed(releaseType, "test-cp-uxp", "uxp-release", obj{"spec": withRole, "status": deployed}),
			},
			expected: list{
				expect(releaseType, "test-cp-uxp", exactValues(uxpManagerValues(obj{"metering": uxpMetering}))),
			},
		},

		// Without installFrom the role has its own bucket, and nothing else. The document is what live policies have.
		{
			name:     "backup-policy-own-bucket",
			xr:       xr(obj{"backup": backupOn}),
			observed: withBackupAccess(),
			expected: list{
				expect(policyType, "test-cp-backup-s3", forProvider(obj{"policy": ownBucketPolicy})),
				composesBackup(),
			},
		},

		// The Bucket is for the old location's bucket. The provider can't move it to another, whatever its external name says. So
		// it goes, and the bucket stays with its backups, because the Bucket has no Delete in its policies. The configuration
		// and the access are for the new bucket already.
		{
			name:     "backup-location-changed-bucket-there",
			xr:       xr(obj{"backup": backupOn}),
			observed: append(withBackupAccess(), bucketOf("before-bucket", provisionPolicies)),
			expected: list{
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{"bucket": "my-backup-bucket"}}})),
				expect(policyType, "test-cp-backup-s3", forProvider(obj{"policy": ownBucketPolicy})),
				composesWithoutBucket(),
			},
		},

		// It is gone. The new one creates the bucket of the new location, in the region for that.
		{
			name:     "backup-location-changed-bucket-gone",
			xr:       xr(obj{"backup": merge(backupOn, obj{"bucketRegion": "eu-west-1"})}),
			observed: withBackupAccess(),
			expected: list{
				expectBucket("my-backup-bucket", "eu-west-1", provisionPolicies),
				composesBackup(),
			},
		},

		// This one would delete the bucket with all its backups, so it doesn't go before it has lost Delete.
		{
			name:     "backup-location-changed-bucket-with-delete",
			xr:       xr(obj{"backup": merge(backupOn, obj{"bucketRegion": "eu-west-1"})}),
			observed: append(withBackupAccess(), bucketOf("before-bucket", list{"*"})),
			expected: list{
				expectBucket("before-bucket", "us-west-2", provisionPolicies),
				composesBackup(),
			},
		},

		// The Bucket of a location that didn't change stays as it is.
		{
			name:     "backup-location-unchanged",
			xr:       xr(obj{"backup": merge(backupOn, obj{"bucketRegion": "us-west-2"})}),
			observed: append(withBackupAccess(), bucketOf("my-backup-bucket", provisionPolicies)),
			expected: list{
				expectBucket("my-backup-bucket", "us-west-2", provisionPolicies),
				composesBackup(),
			},
		},

		// The location is taken out, and bucketRegion with it. The backup stays in its bucket, which is in another region than
		// the cluster. Both the Bucket and the S3 client of the BackupConfig need that one.
		{
			name: "backup-location-taken-out-other-region",
			xr:   xr(obj{"backup": obj{"enabled": "yes"}}),
			observed: append(withBackupAccess(),
				bucketOf("my-backup-bucket", provisionPolicies),
				observed(policyType, "test-cp-backup-s3", "backup-s3-policy", ready)),
			expected: list{
				expectBucket("my-backup-bucket", "us-west-2", provisionPolicies),
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{
					"bucket": "my-backup-bucket",
					"config": obj{"region": "us-west-2"},
				}}})),
				composesBackup(),
			},
		},

		// ObserveOnly watches the bucket of the new location instead. Nothing changes in AWS.
		{
			name:     "backup-location-changed-observe-only",
			xr:       xr(obj{"backup": backupOn, "managementMode": "ObserveOnly"}),
			observed: append(withBackupAccess(), bucketOf("before-bucket", observePolicies)),
			expected: list{composesWithoutBucket()},
		},

		// A control plane that is torn down gets no new bucket first.
		{
			name:     "backup-location-changed-deprovision",
			xr:       xr(obj{"backup": merge(backupOn, obj{"bucketRegion": "eu-west-1"}), "managementMode": "Deprovision"}),
			observed: append(withBackupAccess(), bucketOf("before-bucket", list{"Observe", "Create"})),
			expected: list{
				expectBucket("before-bucket", "us-west-2", list{"Observe", "Create"}),
				composesBackup(),
			},
		},

		// The backup of another control plane. Its bucket gets a BackupConfig of its own, without a region: bucketRegion
		// is the new bucket's. The Restore waits until UXP's controller can read the backup.
		{
			name:     "with-install-from",
			xr:       xr(obj{"backup": installFrom}),
			observed: withBackupAccess("backup-policy-attachment"),
			expected: list{
				expect(objectType, "test-cp-backup-config", manifest(obj{"spec": obj{"objectStorage": obj{
					"bucket": "my-backup-bucket",
					"config": obj{"region": "us-west-2"},
				}}})),
				expect(objectType, "test-cp-backup-source-config", manifest(exact(sourceConfig).(obj))),
				expect(policyType, "test-cp-backup-s3", forProvider(obj{"policy": sourceBucketPolicy})),
				composesBackup(ref{objectType, "test-cp-backup-source-config"}),
			},
		},

		// Nothing updates the Restore or deletes it with its Object.
		{
			name:     "install-from-restores",
			xr:       xr(obj{"backup": installFrom}),
			observed: withBackupAccess(),
			expected: list{
				expect(objectType, "test-cp-backup-restore", merge(
					policies(list{"Observe", "Create"}),
					manifest(exact(restoreOf("test-cp-backup-source", "old-cp-backup-002")).(obj)),
				)),
				composesBackup(ref{objectType, "test-cp-backup-source-config"}, ref{objectType, "test-cp-backup-restore"}),
			},
		},

		// Earlier versions composed a Restore that UXP refuses. Until UXP's controller can read the backup, the Object that
		// is left of it keeps that one, because a valid one would be created at once.
		{
			name:     "install-from-upgraded-waits",
			xr:       xr(obj{"backup": installFrom}),
			observed: append(withBackupAccess("backup-policy-attachment"), refusedRestoreObject()),
			expected: list{
				expect(objectType, "test-cp-backup-restore", merge(
					policies(list{"Observe", "Create"}),
					manifest(exact(refusedRestore).(obj)),
				)),
				composesBackup(ref{objectType, "test-cp-backup-source-config"}, ref{objectType, "test-cp-backup-restore"}),
			},
		},
		{
			name:     "install-from-upgraded-restores",
			xr:       xr(obj{"backup": installFrom}),
			observed: append(withBackupAccess(), refusedRestoreObject()),
			expected: list{
				expect(objectType, "test-cp-backup-restore", merge(
					policies(list{"Observe", "Create"}),
					manifest(exact(restoreOf("test-cp-backup-source", "old-cp-backup-002")).(obj)),
				)),
			},
		},

		// The backup is in the control plane's own bucket, which it can read already.
		{
			name: "install-from-own-bucket",
			xr: xr(obj{"backup": merge(backupOn, obj{
				"installFrom": obj{"location": "arn:aws:s3:::my-backup-bucket", "name": "lost-cp-backup-007"},
			})}),
			observed: withBackupAccess(),
			expected: list{
				expect(objectType, "test-cp-backup-restore", manifest(exact(restoreOf("test-cp-backup", "lost-cp-backup-007")).(obj))),
				expect(policyType, "test-cp-backup-s3", forProvider(obj{"policy": ownBucketPolicy})),
				composesBackup(ref{objectType, "test-cp-backup-restore"}),
			},
		},

		// Restored. From here on the Object only watches, also when UXP's release fails for a while.
		{
			name: "install-from-restored",
			xr:   xr(obj{"backup": installFrom}),
			observed: list{
				observed(releaseType, "test-cp-uxp", "uxp-release", obj{"status": obj{"atProvider": obj{"state": "failed"}}}),
				observed(objectType, "test-cp-backup-restore", "backup-restore", obj{
					"spec":   policies(list{"Observe", "Create"}),
					"status": obj{"atProvider": obj{"manifest": obj{"status": obj{"phase": "Completed"}}}},
				}),
			},
			expected: list{expect(objectType, "test-cp-backup-restore", policies(observePolicies))},
		},

		// Someone deleted the finished Restore in the cluster. Another one would put the old state back.
		{
			name: "install-from-restore-deleted",
			xr:   xr(obj{"backup": installFrom}),
			observed: append(withBackupAccess(),
				observed(objectType, "test-cp-backup-restore", "backup-restore", obj{"spec": policies(observePolicies)})),
			expected: list{expect(objectType, "test-cp-backup-restore", policies(observePolicies))},
		},

		// A control plane that is torn down isn't restored first.
		{
			name:     "install-from-deprovision",
			xr:       xr(obj{"backup": installFrom, "managementMode": "Deprovision"}),
			observed: withBackupAccess(),
			expected: list{composesBackup(ref{objectType, "test-cp-backup-source-config"})},
		},
	}
}

// nothingBackedUp is what the condition says while there is no bucket either.
const nothingBackedUp = "Backup is on, but spec.parameters.backup.location is missing or isn't the ARN of an S3 bucket, so " +
	"nothing is backed up. Set it to the ARN of the bucket for the backups."

// locationMissing is the condition of an XR whose backup is on without a usable location.
func locationMissing(message string) obj {
	return obj{"type": "BackupLocationMissing", "status": "True", "reason": "MissingField", "message": message}
}

// installFrom restores from another bucket than the control plane's own, which is in another region than its cluster.
var installFrom = merge(backupOn, obj{
	"bucketRegion": "us-west-2",
	"installFrom":  obj{"location": "arn:aws:s3:::old-cp-bucket", "name": "old-cp-backup-002"},
})

var sourceConfig = obj{
	"apiVersion": "admin.uxp.upbound.io/v1beta1",
	"kind":       "BackupConfig",
	"metadata":   obj{"name": "test-cp-backup-source"},
	"spec": obj{"objectStorage": obj{
		"provider":    "AWS",
		"bucket":      "old-cp-bucket",
		"credentials": obj{"source": "InjectedIdentity"},
		"config":      obj{"endpoint": "s3.amazonaws.com"},
	}},
}

func restoreOf(config, backup string) obj {
	return obj{
		"apiVersion": "admin.uxp.upbound.io/v1beta1",
		"kind":       "Restore",
		"metadata":   obj{"name": "test-cp-restore"},
		"spec":       obj{"configRef": obj{"name": config}, "backupName": backup},
	}
}

// refusedRestore is what earlier versions composed for installFrom. UXP's Restore has neither of the two fields.
var refusedRestore = obj{
	"apiVersion": "admin.uxp.upbound.io/v1beta1",
	"kind":       "Restore",
	"metadata":   obj{"name": "test-cp-restore"},
	"spec": obj{
		"backupRef": obj{"name": "old-cp-backup-002"},
		"backupLocation": obj{
			"provider":    "AWS",
			"bucket":      "old-cp-bucket",
			"credentials": obj{"source": "InjectedIdentity"},
			"config":      obj{"endpoint": "s3.amazonaws.com", "region": "us-west-2"},
		},
	},
}

func refusedRestoreObject() obj {
	return observed(objectType, "test-cp-backup-restore", "backup-restore", obj{
		"spec": merge(policies(list{"*"}), manifest(refusedRestore)),
	})
}

const (
	ownBucketStatement = `{"Effect": "Allow", ` +
		`"Action": ["s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"], ` +
		`"Resource": ["arn:aws:s3:::my-backup-bucket", "arn:aws:s3:::my-backup-bucket/*"]}`
	ownBucketPolicy = `{"Version": "2012-10-17", "Statement": [` + ownBucketStatement + `]}`
	// The source is only read.
	sourceBucketStatement = `{"Effect": "Allow", ` +
		`"Action": ["s3:ListBucket", "s3:GetBucketLocation", "s3:GetObject"], ` +
		`"Resource": ["arn:aws:s3:::old-cp-bucket", "arn:aws:s3:::old-cp-bucket/*"]}`
	sourceBucketPolicy     = `{"Version": "2012-10-17", "Statement": [` + ownBucketStatement + `, ` + sourceBucketStatement + `]}`
	onlySourceBucketPolicy = `{"Version": "2012-10-17", "Statement": [` + sourceBucketStatement + `]}`
)

var ready = obj{"status": obj{"conditions": list{isReady()}}}

// uxpWithBackupRole is a control plane whose UXP runs with the role for the backups.
func uxpWithBackupRole() list {
	return list{
		observedCluster(obj{
			"clusterArn":    "arn:aws:eks:us-east-1:123456789012:cluster/test-cp-abc12345",
			"oidcIssuerUrl": "https://oidc.eks.us-east-1.amazonaws.com/id/ABC123XYZ",
		}),
		observed(releaseType, "test-cp-uxp", "uxp-release", obj{
			"spec":   uxpManagerValues(obj{"customAnnotations": roleAnnotation("arn:aws:iam::123456789012:role/test-cp-backup-irsa")}),
			"status": deployed,
		}),
	}
}

// withBackupAccess is one whose UXP can read the backups, too, but for the resources missing.
func withBackupAccess(missing ...string) list {
	out := uxpWithBackupRole()
	if !slices.Contains(missing, "backup-policy-attachment") {
		out = append(out, observed(roleAttachmentType, "test-cp-backup-attach", "backup-policy-attachment", ready))
	}
	return append(out,
		observed(objectType, "test-cp-backup-config", "backup-config", ready),
		observed(objectType, "test-cp-backup-source-config", "backup-source-config", ready))
}

// bucketOf is a Bucket for which the provider reports this bucket, in us-west-2, while its external name is that of the
// new location already.
func bucketOf(bucket string, p list) obj {
	return observedAs(bucketType, obj{
		"name": "test-cp-backup-bucket", "namespace": "default",
		"annotations": obj{resourceName: "backup-bucket", externalName: "my-backup-bucket"},
	}, obj{
		"spec":   merge(policies(p), forProvider(obj{"region": "us-west-2"})),
		"status": obj{"atProvider": obj{"id": bucket, "region": "us-west-2"}},
	})
}

// expectBucket expects the Bucket for this bucket.
func expectBucket(bucket, region string, p list) obj {
	return merge(
		expectImported(bucketType, "test-cp-backup-bucket", bucket),
		obj{"spec": merge(policies(p), forProvider(obj{"region": region}))},
	)
}

// composesBackup expects the XR to compose the smallest control plane, its backup with access to the bucket, and more.
func composesBackup(more ...ref) obj {
	return composesWithoutBucket(append([]ref{{bucketType, "test-cp-backup-bucket"}}, more...)...)
}

// composesWithoutBucket is composesBackup without the Bucket.
func composesWithoutBucket(more ...ref) obj {
	return expectXR(composes(resourceRefs(slices.Concat(smallest, backupWithoutBucket, []ref{
		{objectType, "test-cp-backup-config"},
		{policyType, "test-cp-backup-s3"},
		{roleAttachmentType, "test-cp-backup-attach"},
	}, more))))
}

// backupWithoutBucket is what a backup composes that doesn't need its bucket, once UXP runs.
var backupWithoutBucket = []ref{
	{objectType, "test-cp-backup-rbac"},
	{objectType, "test-cp-backup-rbac-binding"},
	{oidcProviderType, "test-cp-oidc"},
	{roleType, "test-cp-backup-irsa"},
	{objectType, "test-cp-backup-sa"},
	{objectType, "test-cp-controller-restart"},
}

// exactValues expects the complete values of a release, and nothing about the rest of its forProvider.
func exactValues(spec obj) obj {
	return forProvider(obj{"values": exact(spec["forProvider"].(obj)["values"])})
}
