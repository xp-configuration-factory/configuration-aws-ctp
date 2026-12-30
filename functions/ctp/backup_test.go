package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// needBucket are the resources that can't be without the name of the bucket.
// access are those of them that a source to restore from needs as well.
var (
	access     = []resource.Name{keyBackupPolicy, keyBackupPolicyAttachment}
	needBucket = append([]resource.Name{keyBackupBucket, keyBackupConfig, keyBackupSchedule}, access...)
)

// withBackup are the parameters with changes to those of the backup.
func withBackup(parameters, changes obj) obj {
	return with(parameters, obj{"backup": with(parameters["backup"].(obj), changes)})
}

// withoutLocation takes the region of the bucket out as well.
func withoutLocation(parameters obj) obj {
	return withBackup(parameters, obj{"location": nil, "bucketRegion": nil})
}

// inOtherRegion has its bucket in another region than the cluster, which is in
// eu-west-1.
func inOtherRegion() obj { return withBackup(everything(), obj{"bucketRegion": "eu-central-1"}) }

func fromOwnBucket() obj {
	return withBackup(everything(), obj{"installFrom": obj{"location": "arn:aws:s3:::my-ctp-backups", "name": "b1"}})
}

func withoutSource() obj { return withBackup(everything(), obj{"installFrom": nil}) }

func (o observations) without(keys ...resource.Name) observations {
	for _, key := range keys {
		o = o.but(key, nil)
	}
	return o
}

// builtWith is everything that the function composes for the parameters, there
// and ready, with the specs and the external names that it gave the resources.
// never are those that were never there.
func builtWith(t *testing.T, parameters obj, never ...resource.Name) observations {
	t.Helper()
	out := settled().without(never...)
	for round := 0; round < 2; round++ { // some of a spec comes from observed specs
		rsp := run(t, parameters, options{observed: out})
		for key := range out {
			if !isComposed(rsp, key) {
				out = out.but(key, nil)
				continue
			}
			out[key]["spec"] = at(rsp, key, "spec")
			if name := annotation(rsp, key, externalNameAnnotation); name != nil {
				out[key]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: name}
			}
		}
	}
	return out
}

// locationMissing is the message of the condition BackupLocationMissing, or empty
// without one.
func locationMissing(t *testing.T, rsp *fnv1.RunFunctionResponse) string {
	t.Helper()
	conditions, _ := status(rsp, "conditions").([]any)
	for _, c := range conditions {
		if dig(c, "type") != "BackupLocationMissing" {
			continue
		}
		if diff := cmp.Diff(obj{"status": "True", "reason": "MissingField"}, obj{"status": dig(c, "status"), "reason": dig(c, "reason")}); diff != "" {
			t.Errorf("condition (-want +got):\n%s", diff)
		}
		message, _ := dig(c, "message").(string)
		if !strings.Contains(message, "spec.parameters.backup.location") {
			t.Errorf("the message doesn't name the field: %q", message)
		}
		return message
	}
	return ""
}

// namesNoBucket fails when a resource has an empty name or an empty bucket.
func namesNoBucket(t *testing.T, rsp *fnv1.RunFunctionResponse) {
	t.Helper()
	bs, err := json.Marshal(rsp.GetDesired().GetResources())
	if err != nil {
		t.Fatal(err)
	}
	// The IAM documents are strings in the JSON, so their quotes are escaped.
	for _, empty := range []string{`"name":""`, `"bucket":""`, `"crossplane.io/external-name":""`, `arn:aws:s3:::\"`, `arn:aws:s3:::/`, `\"Statement\": []`} {
		if strings.Contains(string(bs), empty) {
			t.Errorf("a resource has %s", empty)
		}
	}
}

// Without a location nothing is composed that needs the bucket. The rest of the
// backup is, and so is a restore from another bucket, with access to that one.
func TestBackupWithoutLocation(t *testing.T) {
	const waitsForLocation = ": composed once backup.location is the ARN of an S3 bucket"
	sourceOnly := `{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", ` +
		`"Action": ["s3:ListBucket", "s3:GetBucketLocation", "s3:GetObject"], ` +
		`"Resource": ["arn:aws:s3:::old-backups", "arn:aws:s3:::old-backups/*"]}]}`
	bucketMessage := "backup-bucket, backup-config and backup-schedule" + waitsForLocation
	cases := map[string]struct {
		parameters obj
		missing    []resource.Name // of needBucket
		policy     any
		messages   []string
	}{
		"Source": {withoutLocation(everything()), needBucket[:3], sourceOnly, []string{bucketMessage}},
		"NoSource": {
			withoutLocation(withoutSource()), needBucket, nil,
			[]string{bucketMessage, "backup-s3-policy and backup-policy-attachment" + waitsForLocation},
		},
		"NoARN": {
			withBackup(withoutSource(), obj{"location": "my-ctp-backups"}), needBucket, nil,
			[]string{bucketMessage, "backup-s3-policy and backup-policy-attachment" + waitsForLocation},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			there := builtWith(t, tc.parameters, needBucket...)
			rsp := run(t, tc.parameters, options{observed: there})
			for _, key := range needBucket {
				if want := !slices.Contains(tc.missing, key); isComposed(rsp, key) != want {
					t.Errorf("%s composed: want %v", key, want)
				}
			}
			for key := range there {
				if !isComposed(rsp, key) {
					t.Errorf("%s isn't composed", key)
				}
			}
			namesNoBucket(t, rsp)
			if diff := cmp.Diff(tc.policy, at(rsp, keyBackupPolicy, "spec", "forProvider", "policy")); diff != "" {
				t.Errorf("policy (-want +got):\n%s", diff)
			}
			if locationMissing(t, rsp) == "" {
				t.Error("no condition says that the location is missing")
			}
			s, _ := status(rsp, "backup").(map[string]any)
			if _, ok := s["bucketArn"]; ok || s["enabled"] != "yes" {
				t.Errorf("status.controlplane.backup: want it enabled and without a bucketArn, got %v", s)
			}
			if diff := cmp.Diff(tc.messages, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// identified is the metadata and the spec of everything that is composed.
func identified(rsp *fnv1.RunFunctionResponse) map[string]any {
	out := map[string]any{}
	for name := range rsp.GetDesired().GetResources() {
		key := resource.Name(name)
		out[name] = obj{"metadata": at(rsp, key, "metadata"), "spec": at(rsp, key, "spec")}
	}
	return out
}

// Crossplane deletes what is missing from the desired state. So a location that is
// taken out takes nothing with it: neither the bucket nor UXP's access to it. What
// isn't there waits for a location, unless a restore needs it.
func TestLocationTakenOut(t *testing.T) {
	sources := map[string]struct {
		parameters obj
		foreign    bool
	}{
		"OtherSource": {everything(), true},
		"OwnSource":   {fromOwnBucket(), false},
		"NoSource":    {withoutSource(), false},
		"OtherRegion": {inOtherRegion(), true},
	}
	for source, tc := range sources {
		there := builtWith(t, tc.parameters)
		before := run(t, tc.parameters, options{observed: there})
		for name, gone := range map[string][]resource.Name{
			"AllThere":      nil,
			"NoBucket":      {keyBackupBucket},
			"NoConfig":      {keyBackupConfig},
			"NoSchedule":    {keyBackupSchedule},
			"NoPolicy":      {keyBackupPolicy},
			"NoAttachment":  {keyBackupPolicyAttachment},
			"OnlyTheBucket": {keyBackupConfig, keyBackupSchedule, keyBackupPolicy, keyBackupPolicyAttachment},
			"OnlyTheConfig": {keyBackupBucket, keyBackupSchedule, keyBackupPolicy, keyBackupPolicyAttachment},
			"OnlyThePolicy": {keyBackupBucket, keyBackupConfig, keyBackupSchedule, keyBackupPolicyAttachment},
			"OnlyTheAccess": {keyBackupBucket, keyBackupConfig, keyBackupSchedule},
			"NoAccess":      {keyBackupPolicy, keyBackupPolicyAttachment},
		} {
			t.Run(source+"/"+name, func(t *testing.T) {
				want := identified(before)
				for _, key := range gone {
					if !tc.foreign || !slices.Contains(access, key) {
						delete(want, string(key))
					}
				}
				rsp := run(t, withoutLocation(tc.parameters), options{observed: there.without(gone...)})
				if diff := cmp.Diff(want, identified(rsp)); diff != "" {
					t.Errorf("composed (-with the location +without):\n%s", diff)
				}
				if got := status(rsp, "backup", "bucketArn"); got != "arn:aws:s3:::my-ctp-backups" {
					t.Errorf("status.controlplane.backup.bucketArn: want the bucket in use, got %v", got)
				}
				if m := locationMissing(t, rsp); !strings.Contains(m, "arn:aws:s3:::my-ctp-backups") {
					t.Errorf("the message doesn't name the bucket in use: %q", m)
				}
			})
		}
	}
}

// Also while nothing reports its status.
func TestLocationTakenOutWhileSilent(t *testing.T) {
	there := builtWith(t, inOtherRegion())
	want := identified(run(t, inOtherRegion(), options{observed: there.silent()}))
	got := identified(run(t, withoutLocation(inOtherRegion()), options{observed: there.silent()}))
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("composed (-with the location +without):\n%s", diff)
	}
}

// The bucket is what its external name says, not its resource. Without an external
// name, which earlier versions left empty, the provider names it after its
// resource. The empty names that those versions gave the others go.
func TestBucketInUse(t *testing.T) {
	const nameless = `{"Version": "2012-10-17", "Statement": [{"Effect": "Allow", ` +
		`"Action": ["s3:ListBucket", "s3:GetObject", "s3:PutObject", "s3:DeleteObject"], ` +
		`"Resource": ["arn:aws:s3:::", "arn:aws:s3:::/*"]}]}`
	for name, tc := range map[string]struct {
		annotations obj
		want        string
	}{
		"ExternalName": {obj{externalNameAnnotation: "other-backups"}, "other-backups"},
		"Empty":        {obj{externalNameAnnotation: ""}, "my-ctp-backup-bucket"},
		"None":         {nil, "my-ctp-backup-bucket"},
	} {
		t.Run(name, func(t *testing.T) {
			there := settled()
			if tc.annotations != nil {
				there[keyBackupBucket]["metadata"].(obj)["annotations"] = tc.annotations
			}
			there[keyBackupConfig]["spec"] = obj{"forProvider": obj{"manifest": obj{"spec": obj{"objectStorage": obj{"bucket": ""}}}}}
			there[keyBackupPolicy]["spec"] = obj{"forProvider": obj{"policy": nameless}}
			rsp := run(t, withoutLocation(withoutSource()), options{observed: there})
			got := []any{
				annotation(rsp, keyBackupBucket, externalNameAnnotation),
				at(rsp, keyBackupConfig, "spec", "forProvider", "manifest", "spec", "objectStorage", "bucket"),
				at(rsp, keyBackupPolicy, "spec", "forProvider", "policy"),
			}
			if diff := cmp.Diff([]any{tc.want, tc.want, strings.ReplaceAll(nameless, "s3:::", "s3:::"+tc.want)}, got); diff != "" {
				t.Errorf("bucket of backup-bucket, backup-config and backup-s3-policy (-want +got):\n%s", diff)
			}
			namesNoBucket(t, rsp)
		})
	}
}

// The provider reports which bucket the Bucket is for. That goes before the external
// name, which can be the one of a location that never got its bucket.
func TestReportedBucketInUse(t *testing.T) {
	there := settled().but(keyBackupBucket, obj{"atProvider": obj{"id": "before-backups"}})
	there[keyBackupBucket]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: "my-ctp-backups"}
	rsp := run(t, withoutLocation(withoutSource()), options{observed: there})
	got := []any{
		annotation(rsp, keyBackupBucket, externalNameAnnotation),
		at(rsp, keyBackupConfig, "spec", "forProvider", "manifest", "spec", "objectStorage", "bucket"),
		status(rsp, "backup", "bucketArn"),
	}
	if diff := cmp.Diff([]any{"before-backups", "before-backups", "arn:aws:s3:::before-backups"}, got); diff != "" {
		t.Errorf("bucket of backup-bucket, backup-config and the status (-want +got):\n%s", diff)
	}
}

// Without a location the bucket in use stays in its region, whatever else is there
// to go by. The provider reports two: bucketRegion is where S3 has the bucket, region
// only where the provider was told to look for it.
func TestRegionOfBucketInUse(t *testing.T) {
	const cluster = "eu-west-1"
	for name, tc := range map[string]struct {
		reports      obj    // status.atProvider of the Bucket
		bucketRegion string // of the parameters
		bucket       string // the region in the spec of the Bucket
		config       string // and in that of the BackupConfig
		want         string
	}{
		"ReportedByS3":       {obj{"bucketRegion": "us-west-2", "region": "us-east-2"}, "eu-north-1", "eu-central-1", "eu-west-3", "us-west-2"},
		"ReportedByProvider": {obj{"region": "us-east-2"}, "eu-north-1", "eu-central-1", "eu-west-3", "us-east-2"},
		"Parameter":          {obj{}, "eu-north-1", "eu-central-1", "eu-west-3", "eu-north-1"},
		"Bucket":             {obj{}, "", "eu-central-1", "eu-west-3", "eu-central-1"},
		"BackupConfig":       {obj{}, "", "", "eu-west-3", "eu-west-3"},
		"Unknown":            {obj{}, "", "", "", cluster},
	} {
		t.Run(name, func(t *testing.T) {
			there := settled().but(keyBackupBucket, obj{"atProvider": tc.reports})
			there[keyBackupBucket]["spec"] = obj{"forProvider": obj{"region": tc.bucket}}
			there[keyBackupConfig]["spec"] = obj{"forProvider": obj{"manifest": obj{"spec": obj{"objectStorage": obj{"config": obj{"region": tc.config}}}}}}
			parameters := withoutLocation(everything())
			if tc.bucketRegion != "" {
				parameters = withBackup(parameters, obj{"bucketRegion": tc.bucketRegion})
			}
			rsp := run(t, parameters, options{observed: there})
			got := []any{
				at(rsp, keyBackupBucket, "spec", "forProvider", "region"),
				at(rsp, keyBackupConfig, "spec", "forProvider", "manifest", "spec", "objectStorage", "config", "region"),
			}
			if diff := cmp.Diff([]any{tc.want, tc.want}, got); diff != "" {
				t.Errorf("region of backup-bucket and backup-config (-want +got):\n%s", diff)
			}
		})
	}
}

// Without a location the policy is only for the bucket to restore from. It goes
// with installFrom, as there is no policy for no bucket.
func TestSourceTakenOutWithoutLocation(t *testing.T) {
	there := builtWith(t, withoutLocation(everything()), needBucket[:3]...)
	if _, ok := there[keyBackupPolicy]; !ok {
		t.Fatal("no policy for the bucket to restore from")
	}
	rsp := run(t, withoutLocation(withoutSource()), options{observed: there})
	for _, key := range access {
		if isComposed(rsp, key) {
			t.Errorf("%s is composed", key)
		}
	}
	namesNoBucket(t, rsp)
}

// The condition is there only while the location is missing, and the location that
// is set wins over the bucket that is there.
func TestLocationSet(t *testing.T) {
	there := settled()
	there[keyBackupBucket]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: "other-backups"}
	rsp := run(t, everything(), options{observed: there})
	if m := locationMissing(t, rsp); m != "" {
		t.Errorf("the location is set, but the condition says: %q", m)
	}
	if got := annotation(rsp, keyBackupBucket, externalNameAnnotation); got != "my-ctp-backups" {
		t.Errorf("external name: want the location, got %v", got)
	}
	if got := status(rsp, "backup", "bucketArn"); got != "arn:aws:s3:::my-ctp-backups" {
		t.Errorf("status.controlplane.backup.bucketArn: want the location, got %v", got)
	}
	off := with(everything(), obj{"backup": obj{"enabled": "no"}})
	if m := locationMissing(t, run(t, off, options{observed: there})); m != "" {
		t.Errorf("the backup is off, but the condition says: %q", m)
	}
}

// The provider can't move a Bucket to another bucket. So the one that is there goes
// when the location names another, and then there is one for the location. It goes
// only once its deletion leaves the bucket, and the backups in it.
func TestBucketFollowsLocation(t *testing.T) {
	const old, new = "before-backups", "my-ctp-backups"
	isOld, isNew := obj{"id": old, "region": "us-west-2"}, obj{"id": new, "region": "us-west-2"}
	noDelete := []any{"Observe", "Create", "Update", "LateInitialize"}
	observe := []any{"Observe"}
	leave := []any{"Observe", "Create"}
	moved := "backup-bucket: composed for the bucket my-ctp-backups once the one for before-backups is gone; the bucket before-backups stays, with its backups"
	type bucket struct {
		name, region string
		policies     []any
	}
	for name, tc := range map[string]struct {
		mode     string
		reports  obj     // status.atProvider, nil without one
		policies []any   // that the one that is there has, nil without any
		want     *bucket // nil when none is composed
		message  string
	}{
		"Same":                   {modeFull, isNew, noDelete, &bucket{new, "eu-central-1", noDelete}, ""},
		"SameWithDelete":         {modeFull, isNew, []any{"*"}, &bucket{new, "eu-central-1", noDelete}, ""},
		"SameDeprovision":        {modeDeprovision, isNew, noDelete, &bucket{new, "eu-central-1", leave}, ""},
		"NoBucketYet":            {modeFull, nil, noDelete, &bucket{new, "eu-central-1", noDelete}, ""},
		"NoBucketYetDeprovision": {modeDeprovision, nil, leave, &bucket{new, "eu-central-1", leave}, ""},

		"Other":                {modeFull, isOld, noDelete, nil, moved},
		"OtherProvision":       {modeProvision, isOld, noDelete, nil, moved},
		"OtherAll":             {modeFull, isOld, []any{"*"}, &bucket{old, "us-west-2", noDelete}, moved},
		"OtherNamedDelete":     {modeFull, isOld, append([]any{"Delete"}, noDelete...), &bucket{old, "us-west-2", noDelete}, moved},
		"OtherDefaultPolicies": {modeProvision, isOld, nil, &bucket{old, "us-west-2", noDelete}, moved},
		"OtherWithoutRegion":   {modeFull, obj{"id": old}, []any{"*"}, &bucket{old, "eu-central-1", noDelete}, moved},

		// Nothing in AWS changes when the Bucket goes and another observes.
		"OtherObserveOnly":           {modeObserveOnly, isOld, observe, nil, moved},
		"OtherObserveOnlyWithDelete": {modeObserveOnly, isOld, []any{"*"}, &bucket{old, "us-west-2", observe}, moved},

		// A bucket for backups isn't created on the way out.
		"OtherDeprovision":           {modeDeprovision, isOld, leave, &bucket{old, "us-west-2", leave}, ""},
		"OtherDeprovisionWithDelete": {modeDeprovision, isOld, []any{"*"}, &bucket{old, "us-west-2", leave}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			status := obj{}
			if tc.reports != nil {
				status = obj{"atProvider": tc.reports}
			}
			there := settled().but(keyBackupBucket, status)
			// It can be the new one before the provider has looked at it.
			there[keyBackupBucket]["metadata"].(obj)["annotations"] = obj{externalNameAnnotation: new}
			there[keyBackupBucket]["spec"] = obj{}
			if tc.policies != nil {
				there[keyBackupBucket]["spec"] = obj{"managementPolicies": tc.policies}
			}
			parameters := with(withBackup(everything(), obj{"bucketRegion": "eu-central-1"}), obj{"managementMode": tc.mode})
			rsp := run(t, parameters, options{observed: there})

			if isComposed(rsp, keyBackupBucket) != (tc.want != nil) {
				t.Fatalf("backup-bucket composed: want %v", tc.want != nil)
			}
			if tc.want != nil {
				if diff := cmp.Diff([]any{tc.want.name, tc.want.region, any(tc.want.policies)}, []any{
					annotation(rsp, keyBackupBucket, externalNameAnnotation),
					at(rsp, keyBackupBucket, "spec", "forProvider", "region"),
					at(rsp, keyBackupBucket, "spec", "managementPolicies"),
				}); diff != "" {
					t.Errorf("bucket, region and policies of backup-bucket (-want +got):\n%s", diff)
				}
			}
			var want []string
			if tc.message != "" {
				want = []string{tc.message}
			}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
			// The configuration and the access are for the location, whatever the Bucket is for.
			if got := at(rsp, keyBackupConfig, "spec", "forProvider", "manifest", "spec", "objectStorage", "bucket"); got != new {
				t.Errorf("bucket of backup-config: want the location, got %v", got)
			}
			if policy, _ := at(rsp, keyBackupPolicy, "spec", "forProvider", "policy").(string); writableBucket(policy) != new {
				t.Errorf("bucket of backup-s3-policy: want the location, got %s", policy)
			}
		})
	}
}
