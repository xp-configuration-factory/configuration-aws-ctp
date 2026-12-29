package main

import (
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// The nudge changes every two minutes while k8gb's zone is missing, and not at
// all otherwise.
func TestK8gbNudge(t *testing.T) {
	emptyZone := obj{"atProvider": obj{"manifest": obj{"kind": "ConfigMap"}}}
	missing := settled().but(keyK8gbZone, emptyZone)
	idle := obj{"upbound.io/k8gb-bootstrap": "idle"}
	nudging := func(interval string) obj {
		return obj{"upbound.io/k8gb-bootstrap": "nudging", "upbound.io/k8gb-bootstrap-nudge": interval}
	}
	read := obj{"atProvider": obj{"manifest": obj{"kind": "Service"}}}
	cases := map[string]struct {
		mode     string
		observed observations
		now      time.Time
		want     any // nil: no nudge is composed
	}{
		"ZoneMissing":          {"Full", missing, noon, nudging("2026-05-04T12:00:00Z")},
		"SameInterval":         {"Full", missing, noon.Add(-119 * time.Second), nudging("2026-05-04T12:00:00Z")},
		"NextInterval":         {"Full", missing, noon.Add(time.Second), nudging("2026-05-04T12:02:00Z")},
		"OtherTimeZone":        {"Full", missing, noon.In(time.FixedZone("", 3600)), nudging("2026-05-04T12:00:00Z")},
		"Provision":            {"Provision", missing, noon, nudging("2026-05-04T12:00:00Z")},
		"ZoneWritten":          {"Full", settled(), noon, idle},
		"ZoneNotRead":          {"Full", settled().but(keyK8gbZone, obj{}), noon, idle},
		"NoEndpointYet":        {"Full", missing.but(keyK8gbCoreDNS, obj{}), noon, idle},
		"NothingObserved":      {"Full", nil, noon, idle},
		"Deprovision":          {"Deprovision", missing.but(keyK8gbNudge, read), noon, nil},
		"ObserveOnly":          {"ObserveOnly", missing, noon, nil},
		"ObserveOnlyKeepsRead": {"ObserveOnly", missing.but(keyK8gbNudge, read), noon, idle},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := runAt(t, tc.now, requestFor(t, with(everything(), obj{"managementMode": tc.mode}), options{observed: tc.observed}))
			got := at(rsp, keyK8gbNudge, "spec", "forProvider", "manifest", "metadata", "annotations")
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("annotations (-want +got):\n%s", diff)
			}
			if composed := at(rsp, "usage-k8gb-bootstrap-nudge-eks", "kind") != nil; composed != (tc.want != nil) {
				t.Errorf("Usage composed: want %v, got %v", tc.want != nil, composed)
			}
		})
	}
}

// The first installation waits for all addresses, since the load balancer can't
// get them later. One that is there keeps its own while one doesn't report.
func TestK8gbWaitsForItsAddresses(t *testing.T) {
	const all = "eipalloc-0,eipalloc-1,eipalloc-2"
	first := settled().but(keyK8gbRelease, nil)
	noIP := obj{"atProvider": obj{"allocationId": "eipalloc-1"}}
	replaced := obj{"atProvider": obj{"allocationId": "eipalloc-9", "publicIp": "52.0.0.9"}}
	cases := map[string]struct {
		observed    observations
		allocations any
	}{
		"All":                  {first, all},
		"OneMissing":           {first.but(keyK8gbEIP(1), nil), nil},
		"OneWithNoIP":          {first.but(keyK8gbEIP(1), noIP), nil},
		"InstalledOneMissing":  {installed(t).but(keyK8gbEIP(1), nil), all},
		"InstalledOneWithNoIP": {installed(t).but(keyK8gbEIP(1), noIP), all},
		"InstalledOneReplaced": {installed(t).but(keyK8gbEIP(1), replaced), "eipalloc-0,eipalloc-9,eipalloc-2"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed})
			got := at(rsp, keyK8gbRelease, "spec", "forProvider", "values",
				"coredns", "service", "annotations", "service.beta.kubernetes.io/aws-load-balancer-eip-allocations")
			if got != tc.allocations {
				t.Errorf("allocations: want %v, got %v", tc.allocations, got)
			}
			if composed := isComposed(rsp, keyK8gbRelease); composed != (tc.allocations != nil) {
				t.Errorf("release composed: %v", composed)
			}
		})
	}
}

func TestK8gbPeers(t *testing.T) {
	peer := func(id string, k8gb obj) obj {
		return controlPlane("other", "xr-"+id, obj{"id": id, "region": "us-east-1", "k8gb": k8gb})
	}
	zone := obj{"enabled": "yes", "dnsZone": "gslb.example.org"}
	rsp := run(t, everything(), options{observed: settled(), peers: []obj{
		peer("zulu", zone),
		peer("tagged", with(zone, obj{"clusterGeoTag": "eu-one"})),
		peer("alpha", zone),
		peer("alpha", zone),
		peer("off", with(zone, obj{"enabled": "no"})),
		peer("other-zone", with(zone, obj{"dnsZone": "gslb.example.com"})),
		peer("same-tag", with(zone, obj{"clusterGeoTag": "aws-eu-west-1-my-ctp"})),
		controlPlane("other", "no-k8gb", obj{"id": "no-k8gb"}),
		controlPlane("other", "no-id", obj{"k8gb": zone}),
		controlPlane("platform", "my-xr", everything()),
	}})
	got := at(rsp, keyK8gbRelease, "spec", "forProvider", "values", "k8gb", "extGslbClustersGeoTags")
	if want := "aws-us-east-1-alpha,aws-us-east-1-zulu,eu-one"; got != want {
		t.Errorf("geo tags of the peers: want %q, got %q", want, got)
	}
}
