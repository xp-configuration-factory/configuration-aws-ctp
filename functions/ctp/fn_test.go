package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/testing/protocmp"

	"github.com/crossplane/function-sdk-go/logging"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

type obj = map[string]any

var noon = time.Date(2026, 5, 4, 12, 1, 59, 0, time.UTC)

const secretName = "uxp-license"

// everything are parameters with every add-on on.
func everything() obj {
	return obj{
		"id": "my-ctp", "region": "eu-west-1", "naming": "Deterministic",
		"nodes":                          obj{"count": 3, "instanceType": "m6i.large"},
		"backup":                         obj{"enabled": "yes", "location": "arn:aws:s3:::my-ctp-backups", "schedule": "@daily", "installFrom": obj{"location": "arn:aws:s3:::old-backups", "name": "b1"}},
		"license":                        obj{"secretRef": obj{"name": secretName, "namespace": "licenses"}},
		"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
		"knative":                        obj{"enabled": "yes"},
		"k8gb":                           obj{"enabled": "yes", "dnsZone": "gslb.example.org", "parentZone": "example.org"},
		"argocd":                         obj{"enabled": "yes", "hostname": "argocd.example.org", "url": "https://github.com/example/apps"},
	}
}

// with is parameters with some of them replaced; nil removes one.
func with(parameters obj, changes obj) obj {
	out := maps.Clone(parameters)
	for k, v := range changes {
		if v == nil {
			delete(out, k)
		} else {
			out[k] = v
		}
	}
	return out
}

func controlPlane(namespace, name string, parameters obj) obj {
	return obj{
		"apiVersion": "aws.platform.upbound.io/v1alpha1",
		"kind":       "ControlPlane",
		"metadata":   obj{"name": name, "namespace": namespace},
		"spec":       obj{"parameters": parameters},
	}
}

func protoResource(t *testing.T, v any) *fnv1.Resource {
	t.Helper()
	bs, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return &fnv1.Resource{Resource: resource.MustStructJSON(string(bs))}
}

func condition(conditionType, status string) obj {
	return obj{"type": conditionType, "status": status}
}

// reports is what the function reads from an observed resource, in status.
func reports(key resource.Name) obj {
	manifest := func(m obj) obj { return obj{"atProvider": obj{"manifest": m}} }
	switch key {
	case keyNetwork:
		return obj{"vpcId": "vpc-1"}
	case keyCluster:
		return obj{"eks": obj{
			"clusterArn":    "arn:aws:eks:eu-west-1:123456789012:cluster/my-ctp-eks",
			"oidcIssuerUrl": "https://oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ",
			"nodeGroup":     obj{"instanceType": "m6i.large"},
		}}
	case keyBackupRestore:
		return manifest(obj{"kind": "Restore", "status": obj{"phase": "Completed"}})
	case keyKnativeServing:
		return manifest(obj{"status": obj{"conditions": []any{condition("Ready", "True")}}})
	case keyK8gbCoreDNS:
		return manifest(obj{"status": obj{"loadBalancer": obj{"ingress": []any{obj{"hostname": "nlb.example.com"}}}}})
	case keyK8gbZone:
		return manifest(obj{"kind": "ConfigMap", "data": obj{"zone": "x"}})
	}
	if k8gbEIPKey.MatchString(string(key)) {
		i := strings.TrimPrefix(string(key), "k8gb-eip-")
		return obj{"atProvider": obj{"allocationId": "eipalloc-" + i, "publicIp": "52.0.0." + i}}
	}
	if identities[key].kind == "Release" {
		return obj{"atProvider": obj{"state": "deployed"}}
	}
	return obj{}
}

type observations map[resource.Name]obj

// settled is every resource that isn't a Usage, there and ready.
func settled() observations {
	out := observations{}
	for _, key := range append(slices.Collect(maps.Keys(identities)), keyK8gbEIP(0), keyK8gbEIP(1), keyK8gbEIP(2)) {
		id, _ := identityOf(key)
		status := reports(key)
		status["conditions"] = []any{condition("Synced", "True"), condition("Ready", "True")}
		out[key] = obj{
			"apiVersion": id.apiVersion,
			"kind":       id.kind,
			"metadata":   obj{"name": id.name("my-ctp"), "namespace": "platform"},
			"status":     status,
		}
	}
	return out
}

// but replaces the status of one resource; nil removes the resource.
func (o observations) but(key resource.Name, status obj) observations {
	out := maps.Clone(o)
	if status == nil {
		delete(out, key)
		return out
	}
	out[key] = maps.Clone(o[key])
	out[key]["status"] = status
	return out
}

type options struct {
	xr       obj // instead of one with the parameters
	observed observations
	context  obj
	peers    []obj
}

func requestFor(t *testing.T, parameters obj, o options) *fnv1.RunFunctionRequest {
	t.Helper()
	if o.xr == nil {
		o.xr = controlPlane("platform", "my-xr", parameters)
	}
	req := &fnv1.RunFunctionRequest{Observed: &fnv1.State{Composite: protoResource(t, o.xr), Resources: map[string]*fnv1.Resource{}}}
	for key, r := range o.observed {
		req.Observed.Resources[string(key)] = protoResource(t, r)
	}
	if o.context != nil {
		req.Context = protoResource(t, o.context).GetResource()
	}
	if o.peers != nil {
		found := &fnv1.Resources{}
		for _, p := range o.peers {
			found.Items = append(found.Items, protoResource(t, p))
		}
		req.RequiredResources = map[string]*fnv1.Resources{lookupControlPlanes: found}
	}
	return req
}

func runAt(t *testing.T, now time.Time, req *fnv1.RunFunctionRequest) *fnv1.RunFunctionResponse {
	t.Helper()
	f := &Function{log: logging.NewNopLogger(), now: func() time.Time { return now }}
	rsp, err := f.RunFunction(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	return rsp
}

func messages(rsp *fnv1.RunFunctionResponse, severity fnv1.Severity) []string {
	var out []string
	for _, r := range rsp.GetResults() {
		if r.GetSeverity() == severity {
			out = append(out, r.GetMessage())
		}
	}
	return out
}

// run fails on a Fatal result.
func run(t *testing.T, parameters obj, o options) *fnv1.RunFunctionResponse {
	t.Helper()
	rsp := runAt(t, noon, requestFor(t, parameters, o))
	if fatal := messages(rsp, fnv1.Severity_SEVERITY_FATAL); len(fatal) != 0 {
		t.Fatalf("fatal results: %q", fatal)
	}
	return rsp
}

func composedNames(rsp *fnv1.RunFunctionResponse) []string {
	return slices.Sorted(maps.Keys(rsp.GetDesired().GetResources()))
}

func isComposed(rsp *fnv1.RunFunctionResponse, key resource.Name) bool {
	return rsp.GetDesired().GetResources()[string(key)] != nil
}

// at reads a value of a composed resource, or nil.
func at(rsp *fnv1.RunFunctionResponse, key resource.Name, path ...string) any {
	return dig(rsp.GetDesired().GetResources()[string(key)].GetResource().AsMap(), path...)
}

func status(rsp *fnv1.RunFunctionResponse, path ...string) any {
	return dig(rsp.GetDesired().GetComposite().GetResource().AsMap(), append([]string{"status", "controlplane"}, path...)...)
}

func dig(v any, path ...string) any {
	for _, p := range path {
		m, _ := v.(map[string]any)
		v = m[p]
	}
	return v
}

func annotation(rsp *fnv1.RunFunctionResponse, key resource.Name, name string) any {
	return at(rsp, key, "metadata", "annotations", name)
}

// Every resource is composed, with the identity that names.go gives it, in the
// XR's namespace. The composition tests pin the names themselves.
func TestIdentity(t *testing.T) {
	rsp := run(t, everything(), options{observed: settled()})
	want := map[string]bool{string(keyK8gbEIP(0)): true, string(keyK8gbEIP(1)): true, string(keyK8gbEIP(2)): true}
	for key := range identities {
		want[string(key)] = true
	}
	usages := 0
	for name, r := range rsp.GetDesired().GetResources() {
		got := r.GetResource().AsMap()
		id, err := identityOf(resource.Name(name))
		if err != nil {
			t.Error(err)
			continue
		}
		if diff := cmp.Diff(obj{"name": id.name("my-ctp"), "namespace": "platform"}, obj{
			"name": dig(got, "metadata", "name"), "namespace": dig(got, "metadata", "namespace"),
		}); diff != "" {
			t.Errorf("%s (-want +got):\n%s", name, diff)
		}
		if got["kind"] == "Usage" {
			usages++
			if !strings.HasPrefix(name, "usage-") {
				t.Errorf("%s is a Usage", name)
			}
			continue
		}
		if !want[name] {
			t.Errorf("%s is composed, but isn't expected", name)
		}
		delete(want, name)
	}
	if len(want) != 0 {
		t.Errorf("not composed: %v", slices.Sorted(maps.Keys(want)))
	}
	if total := len(rsp.GetDesired().GetResources()); total != 82 || usages != 35 {
		t.Errorf("want 82 resources with 35 Usages, got %d with %d", total, usages)
	}
	if got := messages(rsp, fnv1.Severity_SEVERITY_NORMAL); len(got) != 0 {
		t.Errorf("nothing waits, but there are messages: %q", got)
	}
}

func TestNamespaceDefaults(t *testing.T) {
	xr := controlPlane("", "my-xr", everything())
	delete(xr["metadata"].(obj), "namespace")
	rsp := run(t, nil, options{xr: xr})
	if got := at(rsp, keyNetwork, "metadata", "namespace"); got != "default" {
		t.Errorf("namespace: want default, got %v", got)
	}
}

// A closed gate says what it waits for.
func TestGateMessages(t *testing.T) {
	license := "vpa-release and metrics-server-release: composed once uxp-license is ready"
	backupAccess := "oidc-provider, backup-irsa-role, backup-s3-policy, backup-policy-attachment, backup-sa and controller-restart: "
	cases := map[string]struct {
		parameters obj
		o          options
		want       []string
	}{
		"NothingObserved": {
			parameters: everything(),
			want: []string{
				"envoy-proxy-config and gateway-class: composed once envoy-gateway-release is deployed",
				"lb-controller-pia and lb-controller-release: composed once eks-cluster reports its ARN and network its VPC",
				"k8gb-release: composed once every Elastic IP of its CoreDNS is allocated (0 of 3)",
				"argocd-gateway, argocd-httproute and argocd-gateway-service: composed once envoy-gateway-release is deployed",
				"argocd-issuer and argocd-cert: composed once certmanager-release is deployed",
				"argocd-app: composed once argocd-release is deployed",
				backupAccess + "composed once eks-cluster reports its ARN and its OIDC issuer and uxp-release is deployed",
				"backup-restore: composed once uxp-release is deployed with the backup role, backup-policy-attachment and " +
					"backup-source-config are ready, and a requested license is installed",
				license,
				"knative-operator-release, knative-serving-ns and knative-serving-cr: composed once uxp-license is ready",
				"upbound-runtime-config: composed once vpa-release is deployed or knative-serving-cr serves",
			},
		},
		"KnativeWaitsForItsOperator": {
			parameters: everything(),
			o: options{observed: settled().but(keyKnativeOperatorRelease, obj{}).
				but(keyKnativeServingNamespace, nil).but(keyKnativeServing, nil)},
			want: []string{"knative-serving-ns and knative-serving-cr: composed once certmanager-release and knative-operator-release are deployed"},
		},
		"NoPublicSubnet": {
			parameters: with(everything(), obj{"network": obj{"subnets": []any{
				obj{"availabilityZone": "eu-west-1a", "cidrBlock": "10.0.0.0/20", "type": "private"},
			}}}),
			o:    options{observed: settled()},
			want: []string{"k8gb-release: composed once the network has a public subnet"},
		},
		"LicenseWithheld": {
			parameters: with(everything(), obj{"knative": nil}),
			o: options{
				observed: settled().but(keyLicenseSecret, nil).but(keyLicense, nil).
					but(keyVPARelease, nil).but(keyMetricsServerRelease, nil),
				peers: []obj{claimant("a", "other", "2026-01-01T00:00:00Z", "licenses")},
			},
			want: []string{"uxp-license-secret and uxp-license: composed once ControlPlane a/other no longer claims the license Secret", license},
		},
		"NoAddOns": {
			parameters: obj{"id": "my-ctp", "region": "eu-west-1", "nodes": obj{"count": 1}},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := messages(run(t, tc.parameters, tc.o), fnv1.Severity_SEVERITY_NORMAL)
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("messages (-want +got):\n%s", diff)
			}
		})
	}
}

// managementMode decides the policies of every managed resource but the few that
// have their own.
func TestManagementPolicies(t *testing.T) {
	policies := func(p ...any) []any { return p }
	observe := policies("Observe")
	cases := map[string]struct {
		all, bucket, gate, knativeOperator, patch []any
	}{
		"Full":        {policies("*"), policies("Observe", "Create", "Update", "LateInitialize"), policies("Observe", "Delete"), policies("Create", "Observe"), policies("Observe", "Create", "Update", "LateInitialize")},
		"Provision":   {policies("Observe", "Create", "Update", "LateInitialize"), policies("Observe", "Create", "Update", "LateInitialize"), observe, policies("Create", "Observe"), policies("Observe", "Create", "Update", "LateInitialize")},
		"ObserveOnly": {observe, observe, observe, observe, observe},
		"Deprovision": {policies("Create", "Delete", "Observe"), policies("Observe", "Create"), policies("Observe", "Delete"), policies("Create", "Observe"), policies("Create", "Observe")},
	}
	for mode, tc := range cases {
		t.Run(mode, func(t *testing.T) {
			rsp := run(t, with(everything(), obj{"managementMode": mode}), options{observed: settled()})
			for name, r := range rsp.GetDesired().GetResources() {
				var want any = tc.all
				path := []string{"spec", "managementPolicies"}
				switch key := resource.Name(name); key {
				case keyNetwork, keyCluster:
					path = []string{"spec", "parameters", "managementPolicies"}
				case keyBackupBucket:
					want = tc.bucket
				case keyK8gbCoreDNS, keyArgoCDGatewayService:
					want = tc.gate
				case keyK8gbZone, keyBackupRestore:
					want = observe
				case keyKnativeOperatorRelease:
					want = tc.knativeOperator
				case keyBackupServiceAccount, keyControllerRestart:
					want = tc.patch
				}
				if r.GetResource().AsMap()["kind"] == "Usage" {
					want = nil
				}
				if diff := cmp.Diff(want, at(rsp, resource.Name(name), path...)); diff != "" {
					t.Errorf("%s: management policies (-want +got):\n%s", name, diff)
				}
			}
		})
	}
}

// provider-helm can leave a deployed Release unready. Only the annotation marks
// one ready: another way would change what is composed.
func TestDeployedReleasesAreMarkedReady(t *testing.T) {
	marked := []resource.Name{
		keyUXPRelease, keyCertManagerRelease, keyEnvoyGatewayRelease, keyLBControllerRelease, keyK8gbRelease,
		keyArgoCDRelease, keyKnativeOperatorRelease,
	}
	rsp := run(t, everything(), options{observed: settled()})
	for name, r := range rsp.GetDesired().GetResources() {
		var want any
		if slices.Contains(marked, resource.Name(name)) {
			want = "True"
		}
		if got := annotation(rsp, resource.Name(name), readyAnnotation); got != want {
			t.Errorf("%s: annotation: want %v, got %v", name, want, got)
		}
		if r.GetReady() != fnv1.Ready_READY_UNSPECIFIED {
			t.Errorf("%s: ready is %v", name, r.GetReady())
		}
	}
	for _, key := range marked {
		rsp := run(t, everything(), options{observed: settled().but(key, obj{"atProvider": obj{"state": "failed"}})})
		if got := annotation(rsp, key, readyAnnotation); got != nil {
			t.Errorf("%s failed: annotation: want none, got %v", key, got)
		}
	}
}

// With realtime compositions a value that is new on every run makes each
// reconcile trigger the next.
func TestTimeChangesNothing(t *testing.T) {
	for name, o := range map[string]options{"NothingObserved": {}, "Settled": {observed: settled()}} {
		t.Run(name, func(t *testing.T) {
			req := requestFor(t, everything(), o)
			first := runAt(t, noon, proto.Clone(req).(*fnv1.RunFunctionRequest))
			later := runAt(t, noon.Add(49*time.Hour), proto.Clone(req).(*fnv1.RunFunctionRequest))
			if diff := cmp.Diff(first, later, protocmp.Transform()); diff != "" {
				t.Errorf("response at another time (-first +later):\n%s", diff)
			}
		})
	}
}

// status.controlplane.created is the time the API server gave the XR. Before that
// there is no such key: an empty string is no time.
func TestStatusCreated(t *testing.T) {
	cases := map[string]struct {
		timestamp any
		want      any
	}{
		"Created":       {"2026-03-02T08:07:06Z", "2026-03-02T08:07:06Z"},
		"NoTimestamp":   {nil, nil},
		"NullTimestamp": {json.RawMessage("null"), nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			xr := controlPlane("platform", "my-xr", everything())
			if tc.timestamp != nil {
				xr["metadata"].(obj)["creationTimestamp"] = tc.timestamp
			}
			cp, _ := status(run(t, nil, options{xr: xr})).(map[string]any)
			got, there := cp["created"]
			if got != tc.want || there != (tc.want != nil) {
				t.Errorf("status.controlplane.created: want %v, got %v (there: %t)", tc.want, got, there)
			}
		})
	}
}

// The lookup is asked for only where something reads it. Its set of labels is
// empty but there: without any criterion Crossplane refuses the selector.
func TestLookup(t *testing.T) {
	want := &fnv1.Requirements{Resources: map[string]*fnv1.ResourceSelector{"allControlPlanes": {
		ApiVersion: "aws.platform.upbound.io/v1alpha1",
		Kind:       "ControlPlane",
		Match:      &fnv1.ResourceSelector_MatchLabels{MatchLabels: &fnv1.MatchLabels{}},
	}}}
	cases := map[string]struct {
		changes obj
		want    *fnv1.Requirements
	}{
		"LicenseAndK8gb": {obj{}, want},
		"License":        {obj{"k8gb": nil}, want},
		"K8gb":           {obj{"license": nil}, want},
		"K8gbOff":        {obj{"license": nil, "k8gb": obj{"enabled": "no"}}, nil},
		"Neither":        {obj{"license": nil, "k8gb": nil}, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got := run(t, with(everything(), tc.changes), options{}).GetRequirements()
			if diff := cmp.Diff(tc.want, got, protocmp.Transform()); diff != "" {
				t.Errorf("requirements (-want +got):\n%s", diff)
			}
		})
	}
}

// What earlier pipeline steps desire stays, also in the status.
func TestEarlierSteps(t *testing.T) {
	earlier := func(t *testing.T) *fnv1.State {
		return &fnv1.State{
			Composite: protoResource(t, obj{"status": obj{"other": "x", "controlplane": obj{"extra": "y"}}}),
			Resources: map[string]*fnv1.Resource{"earlier": protoResource(t, obj{"apiVersion": "v1", "kind": "ConfigMap"})},
		}
	}
	t.Run("Kept", func(t *testing.T) {
		req := requestFor(t, everything(), options{})
		req.Desired = earlier(t)
		rsp := runAt(t, noon, req)
		if !slices.Contains(composedNames(rsp), "earlier") || !slices.Contains(composedNames(rsp), string(keyNetwork)) {
			t.Errorf("desired resources: want the earlier one and ours, got %v", composedNames(rsp))
		}
		if got := dig(rsp.GetDesired().GetComposite().GetResource().AsMap(), "status", "other"); got != "x" {
			t.Errorf("status.other: want x, got %v", got)
		}
		if status(rsp, "extra") != "y" || status(rsp, "uxp", "ready") != false {
			t.Errorf("status.controlplane: want the earlier key and ours, got %v", status(rsp))
		}
	})
	t.Run("UntouchedOnAnError", func(t *testing.T) {
		req := requestFor(t, with(everything(), obj{"nodes": "three"}), options{})
		req.Desired = earlier(t)
		rsp := runAt(t, noon, req)
		if fatal := messages(rsp, fnv1.Severity_SEVERITY_FATAL); len(fatal) != 1 || !strings.HasPrefix(fatal[0], "cannot convert composite resource: ") {
			t.Errorf("fatal results: want one about the composite resource, got %q", fatal)
		}
		if diff := cmp.Diff(earlier(t), rsp.GetDesired(), protocmp.Transform()); diff != "" {
			t.Errorf("desired state (-want +got):\n%s", diff)
		}
	})
}

type configMap struct {
	noValidate
	name resource.Name
}

func (c configMap) Build(*input) (built, error) {
	return built{resources: map[resource.Name]*resource.DesiredComposed{c.name: resource.NewDesiredComposed()}}, nil
}

// Without the error one of the two resources would silently be missing.
func TestDuplicateResourceName(t *testing.T) {
	in, err := newInput(requestFor(t, everything(), options{}), noon)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := compose(in, []component{configMap{name: "a"}, configMap{name: "b"}}, nil); err != nil {
		t.Errorf("different names: %v", err)
	}
	_, err = compose(in, []component{configMap{name: "a"}, configMap{name: "a"}}, nil)
	if err == nil || err.Error() != "more than one component builds the resource a" {
		t.Errorf("same name: want an error naming it, got %v", err)
	}
}
