package main

// The control plane with every add-on on, in the states it goes through: with nothing observed, with every gate open,
// settled, settled with one gate closed again, and with everything switched off. What it composes is in fullresources.go.
//
// The XR's name, its id and its namespace differ, and so does every parameter from its default and from every other one.
// The names of the composed resources come from the id, their namespace from the XR.
//
// An observed resource keeps its observed name in the render, whatever the function calls it. So a name is only proven
// where the resource isn't observed: in the first render, or once the gates are open.

import (
	"slices"
	"strings"
)

// --- What is observed ---

func isSynced() obj { return obj{"type": "Synced", "status": "True"} }

// What the function reads from observed resources: the status, by composition resource name.
var fullStatus = map[string]obj{
	"network": {"vpcId": "vpc-0abc123"},
	"eks-cluster": {"eks": obj{
		"clusterArn":    "arn:aws:eks:eu-west-1:123456789012:cluster/my-ctp-cluster",
		"oidcIssuerUrl": "https://oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ",
		"nodeGroup":     obj{"instanceType": "m6i.large"},
	}},
	"k8gb-eip-0": {"atProvider": obj{"allocationId": "eipalloc-000", "publicIp": "52.0.0.1"}},
	"k8gb-eip-1": {"atProvider": obj{"allocationId": "eipalloc-001", "publicIp": "52.0.0.2"}},
	"k8gb-eip-2": {"atProvider": obj{"allocationId": "eipalloc-002", "publicIp": "52.0.0.3"}},
	"knative-serving-cr": {"atProvider": obj{"manifest": obj{"status": obj{
		"conditions": list{isReady()},
	}}}},
	"k8gb-coredns-observe": {"atProvider": obj{"manifest": obj{"status": obj{"loadBalancer": obj{"ingress": list{
		obj{"hostname": "k8gb-nlb-abc123.elb.eu-west-1.amazonaws.com"},
	}}}}}},
	"k8gb-zone-delegation-observe": {"atProvider": obj{"manifest": obj{
		"kind": "ConfigMap",
		"data": obj{"gslb.conf": "gslb.apps.example.org:5353 {}"},
	}}},
	"backup-restore": {"atProvider": obj{"manifest": obj{
		"kind":   "Restore",
		"status": obj{"phase": "Completed"},
	}}},
	"backup-schedule": {"atProvider": obj{"manifest": obj{"status": obj{"lastBackup": "2026-05-04T04:00:00Z"}}}},
}

// The AWS identifiers that the function keeps on what it can import. Every other resource with an external name of its
// own (the roles, the policies) gets none from the function.
var keptExternalNames = map[string]string{
	"k8gb-eip-0":               "eipalloc-000",
	"k8gb-eip-1":               "eipalloc-001",
	"k8gb-eip-2":               "eipalloc-002",
	"lb-controller-pia":        "a-0123456789",
	"lb-controller-attach":     "my-ctp-lb-controller/arn:aws:iam::123456789012:policy/lb",
	"backup-policy-attachment": "my-ctp-backup-irsa/arn:aws:iam::123456789012:policy/s3",
	"oidc-provider":            "arn:aws:iam::123456789012:oidc-provider/oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ",
}

// fullObserved is the resource as Crossplane reads it back, with the annotations that the function gave it. Without its
// name and its namespace it would be ignored.
func fullObserved(key string, fields, annotations obj) obj {
	r := fullResources.get(key)
	return observedAs(r.resourceType, obj{
		"name":        r.name,
		"namespace":   fullNamespace,
		"annotations": merge(r.annotations, annotations),
	}, fields)
}

// statusOf is the status of a resource that is there: what the function reads, if it reads anything.
func statusOf(key string) obj {
	if fullResources.get(key).resourceType == releaseType {
		return deployed
	}
	return fullStatus[key]
}

// settled is everything there, synced and ready.
func settled() list { return settledExcept("", nil) }

// settledExcept is everything there, synced and ready, but for the resource closed, which isn't ready and has the given
// status.
func settledExcept(closed string, closedStatus obj) list {
	out := make(list, 0, len(fullResources.keys))
	for _, key := range fullResources.keys {
		annotations := obj{}
		if name, ok := keptExternalNames[key]; ok {
			annotations[externalName] = name
		} else if strings.HasPrefix(fullResources.get(key).apiVersion, "iam.") {
			annotations[externalName] = "some-aws-id"
		}
		status := merge(statusOf(key), obj{"conditions": list{isReady(), isSynced()}})
		if key == closed {
			status = merge(closedStatus, obj{"conditions": list{obj{"type": "Ready", "status": "False"}, isSynced()}})
		}
		out = append(out, fullObserved(key, obj{"spec": settledSpec(key), "status": status}, annotations))
	}
	return out
}

// settledSpec is the spec that the function gave the resource.
func settledSpec(key string) obj {
	r := fullResources.get(key)
	for _, opt := range onceSettled[key] {
		opt(&r)
	}
	if r.resourceType == releaseType {
		withSpec("forProvider.chart.version", "1.2.3")(&r) // not anyValue
	}
	return r.spec
}

// --- What is expected ---

// set returns a copy of m with the field at path, "a.b", replaced. Every parent has to be there.
func set(m obj, path string, value any) obj {
	first, rest, nested := strings.Cut(path, ".")
	if nested {
		value = set(m[first].(obj), rest, value)
	}
	return merge(m, obj{first: value})
}

// whole expects the whole resource, with the options applied to what fullresources.go says.
func whole(key string, opts ...option) obj {
	r := fullResources.get(key)
	for _, opt := range opts {
		opt(&r)
	}
	return obj{
		"apiVersion": r.apiVersion,
		"kind":       r.kind,
		"metadata":   identity(r.name, fullNamespace, r.annotations),
		"spec":       exact(r.spec),
	}
}

// onceSettled is what differs from fullresources.go once everything is there.
var onceSettled = map[string][]option{
	"uxp-release": {withSpec(uxpManager+".args", list{"--enable-provider-vpa", "--enable-knative-runtime"})},
	"upbound-runtime-config": {
		withSpec("forProvider.manifest.spec.capabilities", list{"ProviderVPA", "FunctionKnativeRuntime"}),
	},
	"lb-controller-release": {withSpec("forProvider.values.replicaCount", 2)},
	"backup-restore":        {withPolicies("Observe")}, // done: never again
}

// wholeOnceSettled expects the whole resource as it is once everything is there.
func wholeOnceSettled(key string) obj {
	opts := slices.Clone(onceSettled[key])
	if name, ok := keptExternalNames[key]; ok {
		opts = append(opts, withExternalName(name))
	}
	return whole(key, opts...)
}

// onlyIdentity expects the resource with its name, namespace and annotations, whatever its spec is.
func onlyIdentity(key string) obj {
	r := fullResources.get(key)
	return obj{
		"apiVersion": r.apiVersion,
		"kind":       r.kind,
		"metadata":   identity(r.name, fullNamespace, r.annotations),
	}
}

// composesExactly expects the XR to compose these resources and no others, and to be Ready or not.
func composesExactly(keys []string, ready string, controlplane any) obj {
	refs := make([]ref, 0, len(keys))
	for _, key := range keys {
		refs = append(refs, fullResources.get(key).ref)
	}
	return observedAs(controlPlaneType, obj{"name": "my-xr", "namespace": fullNamespace}, merge(
		composes(resourceRefs(refs)),
		obj{"status": obj{
			"(conditions[?type == 'Ready'] | [0].status)": ready,
			"controlplane": controlplane,
		}},
	))
}

func allWithout(missing ...string) []string {
	for _, key := range missing {
		fullResources.get(key) // panics where there is none
	}
	return slices.DeleteFunc(slices.Clone(fullResources.keys), func(key string) bool {
		return slices.Contains(missing, key)
	})
}

// What waits for its first creation: for the cluster and a release, for the license or for the Elastic IPs.
var (
	behindUXP = []string{
		"oidc-provider", "backup-irsa-role", "backup-s3-policy", "backup-policy-attachment", "backup-sa",
		"controller-restart",
	}
	behindEnvoyGateway = []string{
		"envoy-proxy-config", "gateway-class", "argocd-gateway", "argocd-httproute", "argocd-gateway-service",
	}
	behindCertManager = []string{"argocd-issuer", "argocd-cert", "knative-serving-ns", "knative-serving-cr"}
	behindArgoCD      = []string{"argocd-app"}
	behindLicense     = []string{
		"vpa-release", "metrics-server-release", "knative-operator-release", "knative-serving-ns", "knative-serving-cr",
	}

	// The Restore also waits for what gives UXP's controller its access.
	restore = []string{"backup-restore"}

	atFirst = allWithout(slices.Concat(
		behindUXP, behindEnvoyGateway, behindCertManager, behindArgoCD, behindLicense, restore,
		[]string{"lb-controller-pia", "lb-controller-release", "k8gb-release", "upbound-runtime-config"},
	)...)
)

// provisioned expects the resource with the policies of managementMode Provision, which never deletes. The mode reaches
// everything with an external resource but the Objects that only watch, and the Network and the EKS.
func provisioned(key string) obj {
	out := onlyIdentity(key)
	switch {
	case fullResources.get(key).resourceType == usageType:
	case key == "k8gb-coredns-observe", key == "k8gb-zone-delegation-observe":
		out["spec"] = policies(observePolicies)
	case key == "network", key == "eks-cluster":
		out["spec"] = parameters(policies(provisionPolicies))
	default:
		out["spec"] = policies(provisionPolicies)
	}
	return out
}

// gates are what has to be there for everything to be composed.
var gates = []string{
	"network", "eks-cluster", "uxp-release", "certmanager-release", "envoy-gateway-release", "argocd-release",
	"vpa-release", "knative-operator-release", "k8gb-eip-0", "k8gb-eip-1", "k8gb-eip-2",
}

const (
	fullNSName  = "gslb-ns-eu-one-gslb-apps.example.org"
	fullCreated = "2026-04-30T09:15:42Z"

	uxpManager = "forProvider.values.upbound.manager"
)

var settledStatus = obj{
	"created": fullCreated,
	"uxp":     obj{"version": "2.3.0-up.2", "ready": true},
	"backup": obj{
		"enabled":        "yes",
		"bucketArn":      "arn:aws:s3:::my-ctp-backups",
		"roleArn":        "arn:aws:iam::123456789012:role/my-ctp-backup-irsa",
		"lastBackupTime": "2026-05-04T04:00:00Z",
	},
	"resources":                      obj{"total": 82, "synced": 82, "ready": 82, "syncedAndReady": 82},
	"nodes":                          obj{"instanceType": "m6i.large", "currentInstanceType": "m6i.large"},
	"license":                        obj{"secretRef": obj{"name": "uxp-license-my-ctp", "namespace": "licenses"}},
	"providerVerticalPodAutoscaling": obj{"enabled": "yes"},
	"knative":                        obj{"enabled": "yes"},
	"k8gb": obj{
		"enabled":         "yes",
		"nsName":          fullNSName,
		"coreDNSEndpoint": "k8gb-nlb-abc123.elb.eu-west-1.amazonaws.com",
		"glueAddresses":   list{"52.0.0.1", "52.0.0.2", "52.0.0.3"},
		"delegationRecord": "gslb.apps.example.org. NS " + fullNSName + ".\n" +
			fullNSName + ". A 52.0.0.1\n" +
			fullNSName + ". A 52.0.0.2\n" +
			fullNSName + ". A 52.0.0.3",
	},
	"conditions": list{obj{
		"type":    "Ready",
		"status":  "True",
		"reason":  "Available",
		"message": "Control plane is ready",
	}},
}

// --- The cases ---

func fullCase(name string, params obj, observed, expected list) testCase {
	return testCase{
		name:     name,
		xr:       controlPlane(created("my-xr", fullNamespace, fullCreated), merge(fullParameters, params)),
		observed: observed,
		expected: expected,
	}
}

// gateClosed is the settled control plane, of which then the resource key isn't ready and has the given status. Crossplane
// deletes what drops out of the render, so nothing may: every resource stays, as it is.
func gateClosed(name, key string, closedStatus obj) testCase {
	expected := list{composesExactly(fullResources.keys, "False", obj{
		"resources": obj{"total": 82, "synced": 82, "ready": 81, "syncedAndReady": 81},
		"uxp":       obj{"version": "2.3.0-up.2", "ready": key != "uxp-release"},
		"conditions": list{obj{
			"type":    "Ready",
			"status":  "False",
			"reason":  "Creating",
			"message": "Waiting for resources: 81/82 ready",
		}},
	})}
	for _, k := range fullResources.keys {
		expected = append(expected, wholeOnceSettled(k))
	}
	return fullCase(name, nil, settledExcept(key, closedStatus), expected)
}

// releaseFailed closes the gate of a release.
func releaseFailed(name, key string) testCase {
	return gateClosed(name, key, obj{"atProvider": obj{"state": "failed"}})
}

func fullCases() []testCase {
	settledExpected := list{composesExactly(fullResources.keys, "True", exact(settledStatus))}
	for _, key := range fullResources.keys {
		settledExpected = append(settledExpected, wholeOnceSettled(key))
	}
	return []testCase{
		firstRender(),
		gatesOpen(),
		fullCase("full-settled", nil, settled(), settledExpected),

		releaseFailed("full-uxp-failed", "uxp-release"),
		releaseFailed("full-envoy-gateway-failed", "envoy-gateway-release"),
		releaseFailed("full-cert-manager-failed", "certmanager-release"),
		releaseFailed("full-argocd-failed", "argocd-release"),
		releaseFailed("full-autoscaler-failed", "vpa-release"),
		releaseFailed("full-knative-operator-failed", "knative-operator-release"),
		// Deployed isn't ready: the chart's last upgrade can have failed.
		gateClosed("full-release-not-ready", "certmanager-release", deployed),
		gateClosed("full-knative-not-serving", "knative-serving-cr", nil),
		gateClosed("full-license-not-ready", "uxp-license", nil),
		// What the resources need from these is in their own specs.
		gateClosed("full-cluster-not-reported", "eks-cluster", nil),
		gateClosed("full-network-not-reported", "network", nil),
		gateClosed("full-elastic-ip-not-reported", "k8gb-eip-1", nil),
		gateClosed("full-pod-identity-not-ready", "lb-controller-pia", nil),

		locationTakenOut(),
		switchedOff(),
	}
}

// locationTakenOut has everything there, and an XR whose backup is still on but no longer has a location. The bucket,
// what uses it and UXP's access to it stay as they are.
func locationTakenOut() testCase {
	expected := list{composesExactly(fullResources.keys, "True", exact(merge(settledStatus, obj{
		"conditions": append(slices.Clone(settledStatus["conditions"].(list)), locationMissing(
			"Backup is on, but spec.parameters.backup.location is missing or isn't the ARN of an S3 bucket. What is "+
				"composed of the backup stays and uses the bucket arn:aws:s3:::my-ctp-backups, but a part that is missing "+
				"isn't composed. Set the location to arn:aws:s3:::my-ctp-backups to keep this bucket.")),
	})))}
	for _, key := range fullResources.keys {
		expected = append(expected, wholeOnceSettled(key))
	}
	backup := merge(fullParameters["backup"].(obj))
	delete(backup, "location")
	return fullCase("full-location-taken-out", obj{"backup": backup}, settled(), expected)
}

// switchedOff has everything there, and an XR that asks for none of the add-ons any more. What was theirs goes.
func switchedOff() testCase {
	off := obj{"enabled": "no"}
	c := fullCase("full-switched-off", obj{
		"backup": off, "providerVerticalPodAutoscaling": off, "knative": off, "k8gb": off, "argocd": off,
	}, settled(), list{
		composesExactly([]string{
			"network", "eks-cluster", "uxp-release", "certmanager-release", "usage-eks-network", "usage-release-eks",
		}, "True", obj{}),
		whole("uxp-release", withSpec(uxpManager, obj{"metering": uxpMetering})),
	})
	delete(c.xr["spec"].(obj)["parameters"].(obj), "license")
	return c
}

// firstRender has nothing observed, in mode Provision.
func firstRender() testCase {
	expected := list{composesExactly(atFirst, "False", obj{})}
	for _, key := range atFirst {
		expected = append(expected, provisioned(key))
	}
	return fullCase("full-first-render", obj{"managementMode": "Provision"}, list{}, expected)
}

// gatesOpen has every resource but the Restore, whole. Only what opens the gates is observed, so that the other names are
// the function's. Knative Serving isn't there yet, so UXP doesn't use it.
func gatesOpen() testCase {
	var observed list
	for _, key := range gates {
		observed = append(observed, fullObserved(key, obj{"status": statusOf(key)}, nil))
	}
	observed = append(observed, fullObserved("uxp-license", obj{"status": obj{"conditions": list{isReady()}}}, nil))

	composed := allWithout(restore...)
	expected := list{composesExactly(composed, "False", obj{})}
	for _, key := range composed {
		expected = append(expected, whole(key))
	}
	return fullCase("full-gates-open", nil, observed, expected)
}
