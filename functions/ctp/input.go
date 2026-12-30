package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/crossplane/crossplane-runtime/v2/pkg/fieldpath"
	"github.com/crossplane/function-sdk-go/errors"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/request"
	"github.com/crossplane/function-sdk-go/resource"

	awsv1alpha1 "dev.upbound.io/models/io/upbound/platform/aws/v1alpha1"
)

const defaultNamespace = "default"

// lookupControlPlanes is the name of the lookup for the ControlPlanes of the
// management cluster.
const lookupControlPlanes = "allControlPlanes"

// input is everything a run needs, read once from the request and never
// changed.
type input struct {
	*parameters

	namespace string // the XR's
	created   string // the XR's creationTimestamp, empty while it has none
	observed  map[resource.Name]resource.ObservedComposed

	deployed map[resource.Name]bool // the Releases whose chart is deployed
	ready    map[resource.Name]bool // the resources with the condition Ready

	// What the Network and the EKS report. All are empty until they do.
	vpcID               string
	clusterName         string
	accountID           string
	runningInstanceType string

	// The access of the backups to their bucket. All are empty until the EKS
	// reports the cluster's OIDC issuer and its account, and without backups.
	oidcHost        string
	oidcProviderARN string
	// backupRoleARN stays once uxp-release or the service account has it, also
	// while the EKS doesn't report the cluster: UXP's controller restarts whenever
	// it changes in the release.
	backupRoleARN string

	// The bucket that the provider reports for backup-bucket, and its region. Both are
	// empty until it has found or created one. The external name can be another
	// already.
	reportedBucket       string
	reportedBucketRegion string

	// restorable is true once UXP's controller can read the backup to restore.
	restorable bool
	// restored is true once there is a Restore, whatever became of it.
	restored bool

	// Knative Serving can be installed once cert-manager and the operator, which
	// bring its CRDs, are deployed.
	knativeInstallable bool
	knativeServes      bool

	// licenseHolder is the other ControlPlane that has the requested license, as
	// namespace/name, or empty.
	licenseHolder string
	// installedLicense is the Secret to install the license from, or nil.
	installedLicense *secretRef
	// licensed is false while a requested license isn't applied: the features
	// that need one wait for it.
	licensed bool

	k8gbPeerGeoTags string // comma-separated
	k8gbEIPs        []elasticIP
	coreDNSEndpoint string
	k8gbNudge       nudge

	discoveredNames map[string]string // external names, by composition resource name

	lookups map[string]*fnv1.ResourceSelector
}

func newInput(req *fnv1.RunFunctionRequest, now time.Time) (*input, error) {
	oxr, err := request.GetObservedCompositeResource(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get observed composite resource")
	}
	p, err := readParameters(oxr)
	if err != nil {
		return nil, err
	}
	observed, err := request.GetObservedComposedResources(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get observed composed resources")
	}
	required, err := request.GetRequiredResources(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get required resources")
	}
	found, err := readDiscovery(req)
	if err != nil {
		return nil, err
	}

	in := &input{
		parameters: p,
		namespace:  cmp.Or(oxr.Resource.GetNamespace(), defaultNamespace),
		created:    stringAt(oxr.Resource.Object, "metadata.creationTimestamp"),
		observed:   observed,
		deployed:   map[resource.Name]bool{},
		ready:      map[resource.Name]bool{},
	}
	for name, o := range observed {
		in.deployed[name] = in.observedString(name, "status.atProvider.state") == "deployed"
		in.ready[name] = hasTrueCondition(o.Resource.Object, "status.conditions", "Ready")
	}
	in.readCluster()
	in.knativeInstallable = in.deployed[keyCertManagerRelease] && in.deployed[keyKnativeOperatorRelease]
	in.knativeServes = in.knativeInstallable && in.exists(keyKnativeServing) &&
		hasTrueCondition(observed[keyKnativeServing].Resource.Object, "status.atProvider.manifest.status.conditions", "Ready")

	if p.license != nil || p.k8gb.enabled {
		// Every ControlPlane in every namespace. The empty set of labels is
		// explicit: a selector without any criterion is invalid.
		in.lookups = map[string]*fnv1.ResourceSelector{lookupControlPlanes: {
			ApiVersion: oxr.Resource.GetAPIVersion(),
			Kind:       oxr.Resource.GetKind(),
			Match:      &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{}},
		}}
	}
	var controlPlanes []*unstructured.Unstructured
	for _, r := range required[lookupControlPlanes] {
		controlPlanes = append(controlPlanes, r.Resource)
	}
	in.readLicense(&oxr.Resource.Unstructured, controlPlanes)
	in.readK8gb(controlPlanes, now)
	in.readBucket()
	in.readRestore()

	// Deterministic naming makes the cluster's name known before the cluster
	// reports it. The discovery needs it from the first reconcile on: see
	// taggedNames.
	clusterName := in.clusterName
	if clusterName == "" && p.naming == string(awsv1alpha1.ControlPlaneSpecParametersNamingDeterministic) {
		clusterName = p.id + "-eks"
	}
	in.discoveredNames = found.externalNames(in, clusterName)
	return in, nil
}

func readParameters(oxr *resource.Composite) (*parameters, error) {
	var spec struct {
		Spec struct {
			Parameters awsv1alpha1.ControlPlaneSpecParameters `json:"parameters"`
		} `json:"spec"`
	}
	if err := convertViaJSON(&spec, oxr.Resource); err != nil {
		return nil, errors.Wrap(err, "cannot convert composite resource")
	}
	return parseParameters(&spec.Spec.Parameters)
}

// readCluster reads what the Network and the EKS report.
func (in *input) readCluster() {
	in.vpcID = in.observedString(keyNetwork, "status.vpcId")
	in.runningInstanceType = in.observedString(keyCluster, "status.eks.nodeGroup.instanceType")

	// arn:aws:eks:<region>:<account>:cluster/<name>
	arn := strings.Split(in.observedString(keyCluster, "status.eks.clusterArn"), ":")
	if len(arn) >= 6 {
		if _, name, ok := strings.Cut(arn[5], "/"); ok {
			in.clusterName, in.accountID = name, arn[4]
		}
	}

	if !in.backup.enabled {
		return
	}
	in.oidcHost = strings.ReplaceAll(in.observedString(keyCluster, "status.eks.oidcIssuerUrl"), "https://", "")
	if in.oidcHost != "" && in.accountID != "" {
		in.oidcProviderARN = fmt.Sprintf("arn:aws:iam::%s:oidc-provider/%s", in.accountID, in.oidcHost)
		in.backupRoleARN = in.roleARN(keyBackupRole)
	} else {
		in.backupRoleARN = cmp.Or(in.observedString(keyUXPRelease, uxpRoleARNPath),
			in.observedString(keyBackupServiceAccount, "spec.forProvider.manifest.metadata.annotations["+roleARNAnnotation+"]"))
	}
}

// uxpRoleARNPath is where uxp-release has the role of UXP's controller.
const uxpRoleARNPath = "spec.forProvider.values.upbound.manager.customAnnotations[" + roleARNAnnotation + "]"

// readBucket reads which bucket backup-bucket is for, and finds the bucket in use
// by a backup that no longer has a location, and its region. What is there of the
// backup stays, and needs both. The provider names a Bucket without an external name after its
// resource.
func (in *input) readBucket() {
	if !in.backup.enabled {
		return
	}
	in.reportedBucket = in.observedString(keyBackupBucket, "status.atProvider.id")
	in.reportedBucketRegion = in.observedString(keyBackupBucket, "status.atProvider.region")
	if in.backup.located {
		in.backup.bucketRegion = cmp.Or(in.backup.bucketRegion, in.region)
		return
	}
	in.backup.bucket = cmp.Or(
		in.reportedBucket,
		in.observedString(keyBackupBucket, "metadata.annotations["+externalNameAnnotation+"]"),
		in.observedString(keyBackupBucket, "metadata.name"),
		in.observedString(keyBackupConfig, "spec.forProvider.manifest.spec.objectStorage.bucket"),
		writableBucket(in.observedString(keyBackupPolicy, "spec.forProvider.policy")),
	)
	// A bucket never changes its region, so what is reported goes before the
	// parameter. bucketRegion is where S3 has the bucket, region where the provider
	// was told to look for it.
	in.backup.bucketRegion = cmp.Or(
		in.observedString(keyBackupBucket, "status.atProvider.bucketRegion"),
		in.reportedBucketRegion,
		in.backup.bucketRegion,
		in.observedString(keyBackupBucket, "spec.forProvider.region"),
		in.observedString(keyBackupConfig, "spec.forProvider.manifest.spec.objectStorage.config.region"),
		in.region,
	)
}

// readRestore reads how far the restore of backup.installFrom is. It comes after
// readLicense, as UXP restores only with a license, and after readBucket, as the
// backup can be in the control plane's own bucket.
func (in *input) readRestore() {
	if !in.backup.restores() {
		return
	}
	in.restorable = in.deployed[keyUXPRelease] && in.observedString(keyUXPRelease, uxpRoleARNPath) != "" &&
		in.ready[keyBackupPolicyAttachment] && in.ready[restoreConfigKey(in)] && in.licensed

	if !in.exists(keyBackupRestore) {
		return
	}
	// The Object loses the manifest when the Restore is deleted in the cluster. Then
	// its policies tell: they have no Create once there was one. In mode ObserveOnly
	// they never have, and a control plane that was observed is one in use.
	in.restored = in.forbids(keyBackupRestore, "Create") || in.observedManifest(keyBackupRestore) != nil
}

// roleARN is the ARN of a role that is composed here, whose name in AWS is its
// name in Kubernetes. It is empty until the EKS reports the account.
func (in *input) roleARN(key resource.Name) string {
	if in.accountID == "" {
		return ""
	}
	return fmt.Sprintf("arn:aws:iam::%s:role/%s", in.accountID, in.objectName(key))
}

func (in *input) policyARN(key resource.Name) string {
	return fmt.Sprintf("arn:aws:iam::%s:policy/%s", in.accountID, in.objectName(key))
}

func (in *input) exists(name resource.Name) bool {
	_, ok := in.observed[name]
	return ok
}

// observedString is empty when the resource or the field isn't there.
func (in *input) observedString(name resource.Name, path string) string {
	if !in.exists(name) {
		return ""
	}
	return stringAt(in.observed[name].Resource.Object, path)
}

// observedStrings is nil when the resource or the list isn't there.
func (in *input) observedStrings(name resource.Name, path string) []string {
	if !in.exists(name) {
		return nil
	}
	list, _ := fieldpath.Pave(in.observed[name].Resource.Object).GetStringArray(path)
	return list
}

// forbids reports whether the management policies of an observed resource leave out
// this action. Without any the provider may do everything.
func (in *input) forbids(name resource.Name, action string) bool {
	policies := in.observedStrings(name, "spec.managementPolicies")
	return len(policies) > 0 && !slices.Contains(policies, action) && !slices.Contains(policies, "*")
}

// scaledUp reports whether the number of replicas at path is there and not 0.
func (in *input) scaledUp(name resource.Name, path string) bool {
	if !in.exists(name) {
		return false
	}
	replicas, _ := in.observed[name].Resource.GetInteger(path)
	return replicas > 0
}

// observedManifest is the object in the cluster that an Object has read, or nil.
func (in *input) observedManifest(name resource.Name) map[string]any {
	return in.observedObject(name, "status.atProvider.manifest")
}

// observedObject is nil when the resource or the field isn't there.
func (in *input) observedObject(name resource.Name, path string) map[string]any {
	if !in.exists(name) {
		return nil
	}
	v, _ := fieldpath.Pave(in.observed[name].Resource.Object).GetValue(path)
	m, _ := v.(map[string]any)
	return m
}

// stringAt is empty when the field isn't there.
func stringAt(object map[string]any, path string) string {
	s, _ := fieldpath.Pave(object).GetString(path)
	return s
}

func hasTrueCondition(object map[string]any, path, conditionType string) bool {
	v, _ := fieldpath.Pave(object).GetValue(path)
	conditions, _ := v.([]any)
	for _, c := range conditions {
		if m, _ := c.(map[string]any); m["type"] == conditionType && m["status"] == "True" {
			return true
		}
	}
	return false
}
