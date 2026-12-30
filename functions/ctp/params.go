package main

import (
	"regexp"
	"slices"
	"strings"

	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/errors"

	awsv1alpha1 "dev.upbound.io/models/io/upbound/platform/aws/v1alpha1"
)

// The values of spec.parameters.managementMode that a rule looks at.
const (
	modeProvision   = "Provision"
	modeObserveOnly = "ObserveOnly"
	modeDeprovision = "Deprovision"
	modeFull        = "Full"
)

// modePolicies are the management policies of a managementMode. Provision and
// ObserveOnly never include Delete, so the control plane stays when its XR is
// removed. Deprovision is the signal to tear it down: it imports and deletes,
// but has no Update and no LateInitialize, because a drifted or broken cluster
// must not have changes pushed to it on the way out.
var modePolicies = map[string][]string{
	modeProvision:   {"Observe", "Create", "Update", "LateInitialize"},
	modeObserveOnly: {"Observe"},
	modeFull:        {"*"},
	modeDeprovision: {"Create", "Delete", "Observe"},
}

// parameters are the XR's spec.parameters, defaulted.
type parameters struct {
	id                 string // also the value of the tag upbound.io/ctp-id, by which AWS resources are found again
	region             string
	providerConfigName string // of the AWS resources
	managementMode     string
	naming             string

	kubernetesVersion string
	nodes             *awsv1alpha1.ControlPlaneSpecParametersNodes
	accessConfig      *awsv1alpha1.ControlPlaneSpecParametersAccessConfig
	principalArn      *string
	vpcCidrBlock      string
	subnets           []subnet

	uxpVersion string
	backup     backupParameters
	license    *secretRef // nil: no license is asked for
	vpa        autoscalingParameters
	knative    feature
	k8gb       k8gbParameters
	argoCD     argoCDParameters
}

type subnet struct {
	AvailabilityZone string `json:"availabilityZone"`
	CidrBlock        string `json:"cidrBlock"`
	Type             string `json:"type"`
}

// feature is an add-on. The status reports one that is mentioned, also when it
// is off.
type feature struct{ mentioned, enabled bool }

// autoscalingParameters are the autoscaling of UXP's providers. The bounds are
// quantities by resource name, "cpu" and "memory", without those that aren't set.
type autoscalingParameters struct {
	feature
	minAllowed, maxAllowed map[string]any
}

type backupParameters struct {
	enabled bool
	// located is true when backup.location is the ARN of a bucket. The XRD doesn't
	// ask for one.
	located bool
	// bucket is the name of the bucket in backup.location. Without one it is that
	// of the bucket in use, which newInput reads, or empty.
	bucket string
	// bucketRegion may differ from the cluster's region, so that the backups
	// survive the loss of that one. Without a location it is that of the bucket in
	// use, which newInput reads.
	bucketRegion string
	schedule     string

	// Both are empty when nothing is to be restored.
	restoreBucket, restoreName string
}

type k8gbParameters struct {
	feature
	dnsZone, parentZone string
	// geoTag is unique per control plane.
	geoTag string
}

type argoCDParameters struct {
	enabled       bool
	hostname, url string
}

// secretRef names a Secret of the management cluster.
type secretRef struct{ name, namespace string }

// restores reports whether the control plane starts from an earlier backup.
func (b backupParameters) restores() bool {
	return b.enabled && b.restoreBucket != "" && b.restoreName != ""
}

// foreignSource is the bucket to restore from when it isn't the control plane's
// own, or empty.
func (b backupParameters) foreignSource() string {
	if !b.restores() || b.restoreBucket == b.bucket {
		return ""
	}
	return b.restoreBucket
}

func parseParameters(in *awsv1alpha1.ControlPlaneSpecParameters) (*parameters, error) {
	p := &parameters{
		id:                 ptr.Deref(in.ID, ""),
		region:             ptr.Deref(in.Region, ""),
		providerConfigName: ptr.Deref(in.ProviderConfigName, "default"),
		managementMode:     string(ptr.Deref(in.ManagementMode, modeFull)),
		naming:             string(ptr.Deref(in.Naming, awsv1alpha1.ControlPlaneSpecParametersNamingGenerated)),
		kubernetesVersion:  string(ptr.Deref(in.Version, awsv1alpha1.ControlPlaneSpecParametersVersion134)),
		nodes:              ptr.To(ptr.Deref(in.Nodes, awsv1alpha1.ControlPlaneSpecParametersNodes{})),
		accessConfig:       in.AccessConfig,
		principalArn:       ptr.Deref(in.Iam, awsv1alpha1.ControlPlaneSpecParametersIam{}).PrincipalArn,
		uxpVersion:         ptr.Deref(ptr.Deref(in.Uxp, awsv1alpha1.ControlPlaneSpecParametersUxp{}).Version, "2.2.1-up.1"),
	}
	if p.accessConfig == nil {
		p.accessConfig = &awsv1alpha1.ControlPlaneSpecParametersAccessConfig{
			AuthenticationMode:                      ptr.To(awsv1alpha1.ControlPlaneSpecParametersAccessConfigAuthenticationModeAPIANDCONFIGMAP),
			BootstrapClusterCreatorAdminPermissions: ptr.To(true),
		}
	}

	network := ptr.Deref(in.Network, awsv1alpha1.ControlPlaneSpecParametersNetwork{})
	p.vpcCidrBlock = ptr.Deref(network.VpcCidrBlock, "192.168.0.0/16")
	if err := convertViaJSON(&p.subnets, network.Subnets); err != nil {
		return nil, errors.Wrap(err, "cannot convert spec.parameters.network.subnets")
	}
	if len(p.subnets) == 0 {
		p.subnets = defaultSubnets(p.region)
	}

	b := ptr.Deref(in.Backup, awsv1alpha1.ControlPlaneSpecParametersBackup{})
	p.backup = backupParameters{
		enabled:      isYes(b.Enabled),
		bucket:       bucketName(ptr.Deref(b.Location, "")),
		bucketRegion: ptr.Deref(b.BucketRegion, ""),
		schedule:     ptr.Deref(b.Schedule, ""),
	}
	p.backup.located = p.backup.bucket != ""
	if from := b.InstallFrom; from != nil {
		p.backup.restoreBucket = bucketName(ptr.Deref(from.Location, ""))
		p.backup.restoreName = ptr.Deref(from.Name, "")
	}

	if in.License != nil && in.License.SecretRef != nil {
		p.license = &secretRef{
			name:      ptr.Deref(in.License.SecretRef.Name, ""),
			namespace: ptr.Deref(in.License.SecretRef.Namespace, defaultNamespace),
		}
	}
	if v := in.ProviderVerticalPodAutoscaling; isSet(v) {
		p.vpa = autoscalingParameters{
			feature:    feature{mentioned: true, enabled: isYes(v.Enabled)},
			minAllowed: quantities(v.MinCPU, v.MinMemory),
			maxAllowed: quantities(v.MaxCPU, v.MaxMemory),
		}
	}
	if k := in.Knative; isSet(k) {
		p.knative = feature{mentioned: true, enabled: isYes(k.Enabled)}
	}
	if k := in.K8Gb; isSet(k) {
		p.k8gb = k8gbParameters{
			feature:    feature{mentioned: true, enabled: isYes(k.Enabled)},
			dnsZone:    ptr.Deref(k.DNSZone, ""),
			parentZone: ptr.Deref(k.ParentZone, ""),
			geoTag:     k8gbGeoTag(ptr.Deref(k.ClusterGeoTag, ""), p.region, p.id),
		}
	}
	if a := in.Argocd; a != nil {
		p.argoCD = argoCDParameters{enabled: isYes(a.Enabled), hostname: ptr.Deref(a.Hostname, ""), url: ptr.Deref(a.URL, "")}
	}
	return p, nil
}

// isSet reports whether an object has any field: an empty one says nothing.
func isSet[T comparable](v *T) bool {
	var empty T
	return v != nil && *v != empty
}

func isYes[T ~string](v *T) bool { return v != nil && *v == "yes" }

func yesOrNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

// quantities are the ones that are set, by resource name.
func quantities(cpu, memory *string) map[string]any {
	out := map[string]any{}
	if q := ptr.Deref(cpu, ""); q != "" {
		out["cpu"] = q
	}
	if q := ptr.Deref(memory, ""); q != "" {
		out["memory"] = q
	}
	return out
}

// defaultSubnets are a public and a private /19 subnet in each of three
// availability zones, so that the control plane survives the loss of one.
func defaultSubnets(region string) []subnet {
	return []subnet{
		{region + "a", "192.168.0.0/19", "public"},
		{region + "b", "192.168.32.0/19", "public"},
		{region + "c", "192.168.64.0/19", "public"},
		{region + "a", "192.168.96.0/19", "private"},
		{region + "b", "192.168.128.0/19", "private"},
		{region + "c", "192.168.160.0/19", "private"},
	}
}

var bucketARNPattern = regexp.MustCompile(`^arn:aws:s3:::([a-z0-9][a-z0-9.-]*[a-z0-9])$`)

// bucketName is the name in the ARN of an S3 bucket, or empty.
func bucketName(arn string) string {
	if m := bucketARNPattern.FindStringSubmatch(arn); m != nil {
		return m[1]
	}
	return ""
}

func bucketARN(name string) string { return "arn:aws:s3:::" + name }

// k8gbGeoTag defaults to the region and the id: the region alone would be the
// same for two control planes in it.
func k8gbGeoTag(explicit, region, id string) string {
	if explicit != "" {
		return explicit
	}
	return strings.Join([]string{"aws", region, id}, "-")
}

func (p *parameters) managementPolicies() []string {
	if policies, ok := modePolicies[p.managementMode]; ok {
		return policies
	}
	return modePolicies[modeFull]
}

// policiesWithoutDelete are those of the managementMode, but for Delete.
func (p *parameters) policiesWithoutDelete() []string {
	policies := p.managementPolicies()
	if slices.Contains(policies, "*") {
		return modePolicies[modeProvision]
	}
	return slices.DeleteFunc(slices.Clone(policies), func(action string) bool { return action == "Delete" })
}

// updates reports whether changes are pushed to resources that exist.
func (p *parameters) updates() bool {
	policies := p.managementPolicies()
	return slices.Contains(policies, "*") || slices.Contains(policies, "Update")
}

// publicSubnets is the number of subnets that an internet-facing load balancer
// spans.
func (p *parameters) publicSubnets() int {
	n := 0
	for _, s := range p.subnets {
		if s.Type == "public" {
			n++
		}
	}
	return n
}

// needsLoadBalancers reports whether an add-on serves traffic from outside.
// The AWS Load Balancer Controller and Envoy Gateway are installed only then.
func (p *parameters) needsLoadBalancers() bool { return p.k8gb.enabled || p.argoCD.enabled }
