package main

import (
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// beforeRestore is everything there but the Restore, with the role in UXP's
// release.
func beforeRestore() observations {
	o := settled().but(keyBackupRestore, nil)
	o[keyUXPRelease]["spec"] = obj{"forProvider": obj{"values": obj{"upbound": obj{"manager": obj{
		"customAnnotations": obj{"eks.amazonaws.com/role-arn": "arn:aws:iam::123456789012:role/my-ctp-backup-irsa"},
	}}}}}
	return o
}

// The Restore waits for everything that UXP needs to read the backup.
func TestRestoreGate(t *testing.T) {
	ownBucket := fromOwnBucket()
	locationGone := beforeRestore().but(keyBackupSourceConfig, nil)
	locationGone[keyBackupBucket]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: "my-ctp-backups"}
	noRole := beforeRestore()
	delete(noRole[keyUXPRelease], "spec")
	cases := map[string]struct {
		parameters obj
		observed   observations
		want       bool
	}{
		"Open":                      {everything(), beforeRestore(), true},
		"OpenForOwnBucket":          {ownBucket, beforeRestore().but(keyBackupSourceConfig, nil), true},
		"OwnBucketLocationGone":     {withoutLocation(ownBucket), locationGone, true},
		"UXPNotDeployed":            {everything(), beforeRestore().but(keyUXPRelease, obj{"atProvider": obj{"state": "pending-install"}}), false},
		"UXPWithoutRole":            {everything(), noRole, false},
		"PolicyNotAttached":         {everything(), beforeRestore().but(keyBackupPolicyAttachment, obj{}), false},
		"SourceConfigNotReady":      {everything(), beforeRestore().but(keyBackupSourceConfig, obj{}), false},
		"OwnConfigNotReady":         {ownBucket, beforeRestore().but(keyBackupConfig, obj{}), false},
		"LicenseNotReady":           {everything(), beforeRestore().but(keyLicense, obj{}), false},
		"NoLicenseRequested":        {with(everything(), obj{"license": nil}), beforeRestore().but(keyLicense, nil), true},
		"GateClosedButRestoreThere": {everything(), settled().but(keyUXPRelease, obj{}).but(keyLicense, obj{}), true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, tc.parameters, options{observed: tc.observed})
			if got := slices.Contains(composedNames(rsp), string(keyBackupRestore)); got != tc.want {
				t.Errorf("Restore composed: want %v, got %v", tc.want, got)
			}
			waits := slices.ContainsFunc(messages(rsp, fnv1.Severity_SEVERITY_NORMAL), func(m string) bool {
				return strings.HasPrefix(m, "backup-restore: ")
			})
			if waits == tc.want {
				t.Errorf("message about the Restore: want %v, got %v", !tc.want, waits)
			}
		})
	}
}

// A second Restore would put an old state over the current one. So the Object
// never updates or deletes the Restore, and creates none once there was one.
func TestRestoreHappensOnce(t *testing.T) {
	object := func(policies []any, status obj) observations {
		o := beforeRestore()
		o[keyBackupRestore] = settled().but(keyBackupRestore, status)[keyBackupRestore]
		o[keyBackupRestore]["spec"] = obj{"managementPolicies": policies}
		return o
	}
	create, observe := []any{"Observe", "Create"}, []any{"Observe"}
	there := reports(keyBackupRestore)
	cases := map[string]struct {
		mode     string
		observed observations
		want     any
	}{
		"Full":        {"Full", beforeRestore(), create},
		"Provision":   {"Provision", beforeRestore(), create},
		"ObserveOnly": {"ObserveOnly", beforeRestore(), observe},
		// The Restore isn't there yet: UXP has refused it, or its CRD is missing.
		"NotCreatedYet":        {"Full", object(create, obj{}), create},
		"NotCreatedInModeFull": {"Full", object([]any{"*"}, obj{}), create},
		"Created":              {"Full", object(create, there), observe},
		"Watched":              {"Full", object(observe, there), observe},
		"DeletedInTheCluster":  {"Full", object(observe, obj{}), observe},
		"Deprovision":          {"Deprovision", beforeRestore(), nil},
		"DeprovisionWhenThere": {"Deprovision", object(observe, there), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, with(everything(), obj{"managementMode": tc.mode}), options{observed: tc.observed})
			if diff := cmp.Diff(tc.want, at(rsp, keyBackupRestore, "spec", "managementPolicies")); diff != "" {
				t.Errorf("management policies of the Restore (-want +got):\n%s", diff)
			}
		})
	}
}

// Earlier versions composed a Restore that UXP refuses. Its Object stays, but it
// gets the Restore that UXP accepts only once that can work.
func TestRestoreFromEarlierVersion(t *testing.T) {
	restoreWith := func(spec obj) obj {
		return obj{
			"apiVersion": "admin.uxp.upbound.io/v1beta1", "kind": "Restore", "metadata": obj{"name": "my-ctp-restore"}, "spec": spec,
		}
	}
	refused := restoreWith(obj{
		"backupRef": obj{"name": "b1"},
		"backupLocation": obj{
			"provider": "AWS", "bucket": "old-backups", "credentials": obj{"source": "InjectedIdentity"},
			"config": obj{"endpoint": "s3.amazonaws.com", "region": "eu-west-1"},
		},
	})
	valid := restoreWith(obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "b1"})
	otherBackup := restoreWith(obj{"configRef": obj{"name": "my-ctp-backup-source"}, "backupName": "b0"})
	open, closed := beforeRestore(), beforeRestore().but(keyBackupSourceConfig, nil)
	waits := []string{"backup-restore: replaced once uxp-release is deployed with the backup role, backup-policy-attachment and " +
		"backup-source-config are ready, and a requested license is installed"}
	cases := map[string]struct {
		observed observations
		there    obj
		want     any
		messages []string
	}{
		"Waits":    {closed, refused, refused, waits},
		"Restores": {open, refused, valid, nil},
		// One that UXP accepts follows backup.installFrom, whatever the gate does.
		"Accepted": {closed, otherBackup, valid, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			o := tc.observed.but(keyBackupRestore, nil)
			o[keyBackupRestore] = settled().but(keyBackupRestore, obj{})[keyBackupRestore]
			o[keyBackupRestore]["spec"] = obj{"managementPolicies": []any{"*"}, "forProvider": obj{"manifest": tc.there}}
			rsp := run(t, everything(), options{observed: o})
			if diff := cmp.Diff(tc.want, at(rsp, keyBackupRestore, "spec", "forProvider", "manifest")); diff != "" {
				t.Errorf("manifest (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff([]any{"Observe", "Create"}, at(rsp, keyBackupRestore, "spec", "managementPolicies")); diff != "" {
				t.Errorf("management policies (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.messages, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// Nothing about a restore is left when it isn't asked for.
func TestNoRestore(t *testing.T) {
	for name, backup := range map[string]obj{
		"NoInstallFrom": {"enabled": "yes", "location": "arn:aws:s3:::my-ctp-backups"},
		"BackupOff":     {"enabled": "no", "installFrom": obj{"location": "arn:aws:s3:::old-backups", "name": "b1"}},
	} {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, with(everything(), obj{"backup": backup}), options{observed: settled()})
			for _, key := range []resource.Name{keyBackupRestore, keyBackupSourceConfig} {
				if slices.Contains(composedNames(rsp), string(key)) {
					t.Errorf("%s is composed", key)
				}
			}
		})
	}
}
