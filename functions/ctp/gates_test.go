package main

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

// installed is settled, with the specs that the function gave the resources.
func installed(t *testing.T) observations {
	t.Helper()
	out := settled()
	for key, spec := range specs(run(t, everything(), options{observed: out})) {
		if r, ok := out[key]; ok {
			r["spec"] = spec
		}
	}
	return out
}

// silent is without what any resource reports: every gate is closed.
func (o observations) silent() observations {
	out := maps.Clone(o)
	for key := range o {
		out = out.but(key, obj{})
	}
	return out
}

func specs(rsp *fnv1.RunFunctionResponse) map[resource.Name]any {
	out := map[resource.Name]any{}
	for name := range rsp.GetDesired().GetResources() {
		out[resource.Name(name)] = at(rsp, resource.Name(name), "spec")
	}
	return out
}

// Crossplane deletes what is missing from the desired state. So whatever a
// resource stops reporting, everything that is there stays, as it is.
func TestClosedGateChangesNothing(t *testing.T) {
	there := installed(t)
	want := specs(run(t, everything(), options{observed: there}))
	check := func(t *testing.T, o options, ignored ...resource.Name) {
		t.Helper()
		rsp := run(t, everything(), o)
		got, want := specs(rsp), maps.Clone(want)
		for _, key := range ignored {
			delete(got, key)
			delete(want, key)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("specs (-everything reported +now):\n%s", diff)
		}
		if waiting := messages(rsp, fnv1.Severity_SEVERITY_NORMAL); len(ignored) == 0 && len(waiting) != 0 {
			t.Errorf("nothing waits for its first creation, but there are messages: %q", waiting)
		}
	}

	for key := range there {
		t.Run("Silent/"+string(key), func(t *testing.T) {
			check(t, options{observed: there.but(key, obj{})})
		})
		// It is composed again, or waits. What was built on it stays.
		t.Run("Gone/"+string(key), func(t *testing.T) {
			check(t, options{observed: there.but(key, nil)}, key)
		})
		if identities[key].kind == "Release" {
			t.Run("Failed/"+string(key), func(t *testing.T) {
				check(t, options{observed: there.but(key, obj{"atProvider": obj{"state": "failed"}})})
			})
		}
	}
	cluster := func(eks obj) observations { return there.but(keyCluster, obj{"eks": eks}) }
	reported := reports(keyCluster)["eks"].(obj)
	t.Run("ClusterWithoutARN", func(t *testing.T) {
		check(t, options{observed: cluster(with(reported, obj{"clusterArn": nil}))})
	})
	t.Run("ClusterWithoutIssuer", func(t *testing.T) {
		check(t, options{observed: cluster(with(reported, obj{"oidcIssuerUrl": nil}))})
	})
	t.Run("LicenseClaimedByAnother", func(t *testing.T) {
		check(t, options{observed: there, peers: []obj{claimant("a", "other", january, "licenses")}})
	})
	t.Run("AllSilent", func(t *testing.T) {
		check(t, options{observed: there.silent()})
	})
}

// What the user switches off goes, whether or not its gates are open.
func TestSwitchedOffIsRemoved(t *testing.T) {
	off := obj{"enabled": "no"}
	argoCD := []resource.Name{
		keyArgoCDRelease, keyArgoCDGateway, keyArgoCDRoute, keyArgoCDGatewayService, keyArgoCDIssuer,
		keyArgoCDCertificate, keyArgoCDApplication,
	}
	k8gb := []resource.Name{
		keyK8gbRelease, keyK8gbCoreDNS, keyK8gbZone, keyK8gbNudge, keyK8gbEIP(0), keyK8gbEIP(1), keyK8gbEIP(2),
	}
	loadBalancers := []resource.Name{
		keyLBControllerRole, keyLBControllerPolicy, keyLBControllerAttachment, keyLBControllerPodIdentity,
		keyLBControllerRelease, keyEnvoyGatewayRelease, keyEnvoyProxy, keyGatewayClass,
	}
	autoscaler := []resource.Name{keyVPARelease, keyMetricsServerRelease}
	knative := []resource.Name{keyKnativeOperatorRelease, keyKnativeServingNamespace, keyKnativeServing}
	both := []any{"--enable-provider-vpa", "--enable-knative-runtime"}
	capabilityOf := map[any]any{"--enable-provider-vpa": "ProviderVPA", "--enable-knative-runtime": "FunctionKnativeRuntime"}

	there := installed(t)
	cases := map[string]struct {
		changes obj
		gone    []resource.Name
		on      []any // the features of UXP, by the argument of its controller
	}{
		"ArgoCD":        {obj{"argocd": off}, argoCD, both},
		"K8gb":          {obj{"k8gb": off}, k8gb, both},
		"ArgoCDAndK8gb": {obj{"argocd": off, "k8gb": nil}, slices.Concat(argoCD, k8gb, loadBalancers), both},
		"Backup": {obj{"backup": off}, []resource.Name{
			keyBackupBucket, keyBackupConfig, keyBackupRBAC, keyBackupRBACBinding, keyBackupSchedule,
			keyOIDCProvider, keyBackupRole, keyBackupPolicy, keyBackupPolicyAttachment, keyBackupServiceAccount,
			keyControllerRestart, keyBackupSourceConfig, keyBackupRestore,
		}, both},
		"License":    {obj{"license": nil}, []resource.Name{keyLicenseSecret, keyLicense}, both},
		"Autoscaler": {obj{"providerVerticalPodAutoscaling": off}, autoscaler, both[1:]},
		"Knative":    {obj{"knative": off}, knative, both[:1]},
		"AutoscalerAndKnative": {
			obj{"providerVerticalPodAutoscaling": off, "knative": off},
			slices.Concat(autoscaler, knative, []resource.Name{keyRuntimeConfig}), nil,
		},
		"Deprovision": {obj{"managementMode": "Deprovision"}, []resource.Name{keyK8gbNudge, keyBackupRestore}, both},
	}
	for name, tc := range cases {
		for state, observed := range map[string]observations{"Settled": there, "Silent": there.silent()} {
			t.Run(name+"/"+state, func(t *testing.T) {
				rsp := run(t, with(everything(), tc.changes), options{observed: observed})
				var gone []resource.Name
				for key := range there {
					if !isComposed(rsp, key) {
						gone = append(gone, key)
					}
				}
				slices.Sort(gone)
				if diff := cmp.Diff(slices.Sorted(slices.Values(tc.gone)), gone); diff != "" {
					t.Errorf("no longer composed (-want +got):\n%s", diff)
				}
				args, _ := at(rsp, keyUXPRelease, "spec", "forProvider", "values", "upbound", "manager", "args").([]any)
				if diff := cmp.Diff(tc.on, args); diff != "" {
					t.Errorf("args of UXP's controller (-want +got):\n%s", diff)
				}
				var want []any
				for _, arg := range tc.on {
					want = append(want, capabilityOf[arg])
				}
				capabilities, _ := at(rsp, keyRuntimeConfig, "spec", "forProvider", "manifest", "spec", "capabilities").([]any)
				if diff := cmp.Diff(want, capabilities); diff != "" {
					t.Errorf("capabilities in the UpboundRuntimeConfig (-want +got):\n%s", diff)
				}
			})
		}
	}
}

// The configuration of UXP's packages stays while one of the features is
// wanted, also when none is on.
func TestRuntimeConfigWithoutFeatures(t *testing.T) {
	knativeOnly := with(everything(), obj{"providerVerticalPodAutoscaling": nil})
	autoscalerOnly := with(everything(), obj{"knative": nil})
	there := settled()
	there[keyRuntimeConfig]["spec"] = specs(run(t, knativeOnly, options{observed: settled()}))[keyRuntimeConfig]

	rsp := run(t, autoscalerOnly, options{observed: there.but(keyVPARelease, obj{})})
	want := obj{"apiVersion": "pkg.upbound.io/v1beta1", "kind": "UpboundRuntimeConfig", "metadata": obj{"name": "default"}}
	if diff := cmp.Diff(any(want), at(rsp, keyRuntimeConfig, "spec", "forProvider", "manifest")); diff != "" {
		t.Errorf("manifest (-want +got):\n%s", diff)
	}
}

// Of the resources behind a gate only those that aren't there wait for it, and
// the message names them alone.
func TestGateHoldsBackWhatIsMissing(t *testing.T) {
	failed := obj{"atProvider": obj{"state": "failed"}}
	issuerOnly := obj{"eks": obj{"oidcIssuerUrl": "https://oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ"}}
	there := installed(t)
	cases := map[string]struct {
		observed observations
		waiting  resource.Name
		waitsFor string
	}{
		"GatewayClass":      {there.but(keyEnvoyGatewayRelease, failed), keyGatewayClass, "envoy-gateway-release is deployed"},
		"ArgoCDRoute":       {there.but(keyEnvoyGatewayRelease, failed), keyArgoCDRoute, "envoy-gateway-release is deployed"},
		"ArgoCDCertificate": {there.but(keyCertManagerRelease, failed), keyArgoCDCertificate, "certmanager-release is deployed"},
		"MetricsServer":     {there.but(keyLicense, obj{}), keyMetricsServerRelease, "uxp-license is ready"},
		"KnativeServing": {
			there.but(keyCertManagerRelease, failed), keyKnativeServing, "certmanager-release and knative-operator-release are deployed",
		},
		"KnativeServingUnlicensed": {there.but(keyLicense, obj{}), keyKnativeServing, "uxp-license is ready"},
		"LBController": {
			there.but(keyNetwork, obj{}), keyLBControllerRelease, "eks-cluster reports its ARN and network its VPC",
		},
		// The role's trust policy names the account, which is in the ARN.
		"BackupRole": {
			there.but(keyCluster, issuerOnly), keyBackupRole,
			"eks-cluster reports its ARN and its OIDC issuer and uxp-release is deployed",
		},
		"BackupRoleUXPFailed": {
			there.but(keyUXPRelease, failed), keyBackupRole,
			"eks-cluster reports its ARN and its OIDC issuer and uxp-release is deployed",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed.but(tc.waiting, nil)})
			for key := range there {
				if composed := isComposed(rsp, key); composed != (key != tc.waiting) {
					t.Errorf("%s composed: %v", key, composed)
				}
			}
			want := []string{string(tc.waiting) + ": composed once " + tc.waitsFor}
			if diff := cmp.Diff(want, messages(rsp, fnv1.Severity_SEVERITY_NORMAL)); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// A value that is nowhere to be found is left out. An empty one would be an
// update of what works, and an empty account makes an ARN that is none.
func TestUnknownValuesAreLeftOut(t *testing.T) {
	forProvider := []string{"spec", "forProvider"}
	fields := map[string]struct {
		key  resource.Name
		path []string
	}{
		"ClusterNameOfAssociation": {keyLBControllerPodIdentity, append(forProvider, "clusterName")},
		"RoleOfAssociation":        {keyLBControllerPodIdentity, append(forProvider, "roleArn")},
		"ClusterNameOfController":  {keyLBControllerRelease, append(forProvider, "values", "clusterName")},
		"VPCOfController":          {keyLBControllerRelease, append(forProvider, "values", "vpcId")},
		"AddressesOfCoreDNS": {keyK8gbRelease, append(forProvider, "values", "coredns", "service", "annotations",
			"service.beta.kubernetes.io/aws-load-balancer-eip-allocations")},
		"Issuer":               {keyOIDCProvider, append(forProvider, "url")},
		"TrustPolicy":          {keyBackupRole, append(forProvider, "assumeRolePolicy")},
		"RoleOfServiceAccount": {keyBackupServiceAccount, append(forProvider, "manifest", "metadata", "annotations", roleARNAnnotation)},
		"RoleInUXPRelease":     {keyUXPRelease, append(forProvider, "values", "upbound", "manager", "customAnnotations")},
	}

	// All is there, but nothing is known about it.
	rsp := run(t, everything(), options{observed: settled().silent()})
	for key := range settled() {
		if !isComposed(rsp, key) {
			t.Errorf("%s isn't composed", key)
		}
	}
	complete := run(t, everything(), options{observed: settled()})
	for name, f := range fields {
		if at(complete, f.key, f.path...) == nil {
			t.Errorf("%s: %v isn't there when it is known", name, f.path)
		}
		if got := at(rsp, f.key, f.path...); got != nil {
			t.Errorf("%s: %s: want nothing, got %q", name, f.key, got)
		}
	}
	// provider-kubernetes gets stuck on an Object that sets nothing but an empty map.
	for key, path := range map[resource.Name]string{keyBackupServiceAccount: "metadata", keyRuntimeConfig: ""} {
		manifest, _ := at(rsp, key, "spec", "forProvider", "manifest").(map[string]any)
		if path != "" {
			manifest, _ = manifest[path].(map[string]any)
		}
		for name, value := range manifest {
			if m, ok := value.(map[string]any); ok && len(m) == 0 {
				t.Errorf("%s: %s is empty", key, name)
			}
		}
	}
	bs, err := json.Marshal(specs(rsp))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(bs), "arn:aws:iam::") {
		t.Errorf("an ARN without an account: %s", bs)
	}
}

// The service account can have the role while the values of UXP's release
// don't yet: earlier versions gave it to the service account alone.
func TestBackupRoleFromServiceAccount(t *testing.T) {
	const role = "arn:aws:iam::123456789012:role/my-ctp-backup-irsa"
	o := installed(t).but(keyCluster, obj{})
	delete(o[keyUXPRelease], "spec")
	rsp := run(t, everything(), options{observed: o})
	want := obj{roleARNAnnotation: role}
	if diff := cmp.Diff(any(want), at(rsp, keyBackupServiceAccount, "spec", "forProvider", "manifest", "metadata", "annotations")); diff != "" {
		t.Errorf("annotations of the service account (-want +got):\n%s", diff)
	}
	if got := status(rsp, "backup", "roleArn"); got != role {
		t.Errorf("status.controlplane.backup.roleArn: want %s, got %v", role, got)
	}
}

// k8gb that runs isn't held back, whatever its addresses report.
func TestK8gbInstallCondition(t *testing.T) {
	installCondition := func(rsp *fnv1.RunFunctionResponse) any {
		conditions, _ := status(rsp, "conditions").([]any)
		for _, c := range conditions {
			if dig(c, "type") == "K8gbInstall" {
				return dig(c, "reason")
			}
		}
		return nil
	}
	lost := installed(t).but(keyK8gbEIP(1), obj{})
	for name, tc := range map[string]struct {
		observed observations
		want     any
	}{
		"Installed":    {lost, nil},
		"NotInstalled": {lost.but(keyK8gbRelease, nil), "WaitingForEIPs"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := installCondition(run(t, everything(), options{observed: tc.observed})); got != tc.want {
				t.Errorf("reason of K8gbInstall: want %v, got %v", tc.want, got)
			}
		})
	}
}
