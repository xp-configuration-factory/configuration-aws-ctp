// Package main generates the E2ETest of the ControlPlane: one real EKS cluster with the whole stack, applied, waited for
// until it is Ready, and deleted.
//
// The one ControlPlane covers UXP with its S3 backup through IRSA, k8gb (the operator and CoreDNS behind a UDP and TCP
// NLB) and Argo CD (its UI behind a Gateway, and the root Application). These bring in cert-manager, Envoy Gateway and
// the AWS Load Balancer Controller with EKS Pod Identity. The XR is Ready only when every composed resource is, so Ready
// covers all of them. It is an installation test: DNS failover isn't tested.
//
// It needs AWS quota for three t3.medium nodes and the load balancers of the add-ons, and takes 40 to 70 minutes. The
// ProviderConfig authenticates by web identity: the output holds no secret.
package main

import (
	"encoding/json"
	"fmt"
	"os"

	"k8s.io/utils/ptr"
	"sigs.k8s.io/yaml"

	metav1 "dev.upbound.io/models/io/k8s/meta/v1"
	metav1alpha1 "dev.upbound.io/models/io/upbound/dev/meta/v1alpha1"
	awsv1beta1 "dev.upbound.io/models/io/upbound/m/aws/v1beta1"
	platformawsv1alpha1 "dev.upbound.io/models/io/upbound/platform/aws/v1alpha1"
)

const (
	// The identity that up presents to AWS has the test's name in it
	// (mcp:<org>/configuration-aws-ctp-uptest-controlplane:provider:provider-aws), and the role trusts that name.
	// Under another name the test can't log in.
	testName = "controlplane"
	roleARN  = "arn:aws:iam::609897127049:role/solutions-e2e-provider-aws"

	// The names of the test's AWS resources start with the XR's name or with its id, which are the same. Leftovers of a
	// run are found by them.
	xrName    = "e2e-test-cp"
	namespace = "platform"
)

func main() {
	manifests := resourcesToItems[metav1alpha1.E2ETestSpecManifestsItem](
		controlPlane(),
	)
	extraResources := resourcesToItems[metav1alpha1.E2ETestSpecExtraResourcesItem](
		map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": namespace}},
		providerConfig(),
	)
	test := metav1alpha1.E2ETest{
		APIVersion: ptr.To(metav1alpha1.E2ETestAPIVersionmetaDevUpboundIoV1Alpha1),
		Kind:       ptr.To(metav1alpha1.E2ETestKindE2ETest),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To(testName)},
		Spec: &metav1alpha1.E2ETestSpec{
			Crossplane: &metav1alpha1.E2ETestSpecCrossplane{
				// Pinned to v2: the package has a ManagedResourceActivationPolicy, which Crossplane v1 doesn't know,
				// and a channel can resolve to v1.
				AutoUpgrade: &metav1alpha1.E2ETestSpecCrossplaneAutoUpgrade{
					Channel: ptr.To(metav1alpha1.E2ETestSpecCrossplaneAutoUpgradeChannelNone),
				},
				Version: ptr.To("2.1.4-up.2"),
			},
			DefaultConditions:     &[]string{"Ready"},
			Manifests:             &manifests,
			ExtraResources:        &extraResources,
			SkipDelete:            ptr.To(false),
			TimeoutSeconds:        ptr.To(5400),
			CleanupTimeoutSeconds: ptr.To(1800),
		},
	}
	// The test runner expects an "items" array, one entry per test.
	out, err := yaml.Marshal(map[string]any{"items": []any{test}})
	if err != nil {
		fmt.Fprintf(os.Stderr, "encoding YAML: %v\n", err)
		os.Exit(1)
	}
	fmt.Print(string(out))
}

// controlPlane is the ControlPlane under test, with every add-on on that needs no license.
func controlPlane() platformawsv1alpha1.ControlPlane {
	return platformawsv1alpha1.ControlPlane{
		APIVersion: ptr.To(platformawsv1alpha1.ControlPlaneAPIVersionawsPlatformUpboundIoV1Alpha1),
		Kind:       ptr.To(platformawsv1alpha1.ControlPlaneKindControlPlane),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To(xrName), Namespace: ptr.To(namespace)},
		Spec: &platformawsv1alpha1.ControlPlaneSpec{
			Parameters: &platformawsv1alpha1.ControlPlaneSpecParameters{
				ID:      ptr.To(xrName),
				Region:  ptr.To("us-east-1"),
				Version: ptr.To(platformawsv1alpha1.ControlPlaneSpecParametersVersion134),
				Nodes: &platformawsv1alpha1.ControlPlaneSpecParametersNodes{
					Count:        ptr.To(3),
					InstanceType: ptr.To("t3.medium"),
				},
				Backup: &platformawsv1alpha1.ControlPlaneSpecParametersBackup{
					Enabled:  ptr.To(platformawsv1alpha1.ControlPlaneSpecParametersBackupEnabledyes),
					Location: ptr.To("arn:aws:s3:::upbound-e2e-test-cp-backup"),
				},
				K8Gb: &platformawsv1alpha1.ControlPlaneSpecParametersK8Gb{
					Enabled:    ptr.To(platformawsv1alpha1.ControlPlaneSpecParametersK8GbEnabledyes),
					DNSZone:    ptr.To("gslb.example.com"),
					ParentZone: ptr.To("example.com"),
					Strategy:   ptr.To(platformawsv1alpha1.ControlPlaneSpecParametersK8GbStrategyfailover),
				},
				Argocd: &platformawsv1alpha1.ControlPlaneSpecParametersArgocd{
					Enabled:  ptr.To(platformawsv1alpha1.ControlPlaneSpecParametersArgocdEnabledyes),
					Hostname: ptr.To("argocd.example.com"),
					URL:      ptr.To("https://github.com/argoproj/argocd-example-apps"),
				},
			},
		},
	}
}

// providerConfig authenticates the AWS providers with the e2e role, by web identity.
func providerConfig() awsv1beta1.ProviderConfig {
	return awsv1beta1.ProviderConfig{
		APIVersion: ptr.To(awsv1beta1.ProviderConfigAPIVersionawsMUpboundIoV1Beta1),
		Kind:       ptr.To(awsv1beta1.ProviderConfigKindProviderConfig),
		Metadata:   &metav1.ObjectMeta{Name: ptr.To("default"), Namespace: ptr.To(namespace)},
		Spec: &awsv1beta1.ProviderConfigSpec{
			Credentials: &awsv1beta1.ProviderConfigSpecCredentials{
				Source: ptr.To(awsv1beta1.ProviderConfigSpecCredentialsSourceUpbound),
				Upbound: &awsv1beta1.ProviderConfigSpecCredentialsUpbound{
					WebIdentity: &awsv1beta1.ProviderConfigSpecCredentialsUpboundWebIdentity{
						RoleARN: ptr.To(roleARN),
					},
				},
			},
		},
	}
}

func resourcesToItems[T any](resources ...any) []T {
	items := make([]T, 0, len(resources))
	for _, r := range resources {
		var item T
		bs, err := json.Marshal(r)
		if err == nil {
			err = json.Unmarshal(bs, &item)
		}
		if err != nil {
			panic(fmt.Sprintf("converting item: %v", err))
		}
		items = append(items, item)
	}
	return items
}
