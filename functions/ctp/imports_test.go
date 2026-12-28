package main

import (
	"maps"
	"testing"

	"github.com/google/go-cmp/cmp"
	"google.golang.org/protobuf/testing/protocmp"

	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/resource"
)

const ec2ARN = "arn:aws:ec2:eu-west-1:123456789012:"

func tags(id, name string) obj { return obj{"upbound.io/ctp-id": id, "upbound.io/ctp-resource": name} }

func tagged(name, arn string) any { return obj{"arn": arn, "tags": tags("my-ctp", name)} }

func association(cluster, id string) string {
	return "arn:aws:eks:eu-west-1:123456789012:podidentityassociation/" + cluster + "/" + id
}

const (
	subnetA = "subnet-eu-west-1a-192-168-0-0-19-public"
	subnetB = "subnet-eu-west-1b-192-168-32-0-19-public"
	rtaA    = "rta-eu-west-1a-192-168-0-0-19-public"
	rtaB    = "rta-eu-west-1b-192-168-32-0-19-public"
)

func subnetEntry(id, name string) obj {
	return obj{"subnetId": id, "vpcId": "vpc-live", "tags": tags("my-ctp", name)}
}

func associated(id, subnetID string) obj {
	return obj{"routeTableAssociationId": id, "subnetId": subnetID, "state": "associated", "main": false}
}

func routeTableEntry(id string, more obj) obj {
	return with(obj{"routeTableId": id, "vpcId": "vpc-live", "tags": tags("my-ctp", "rt")}, more)
}

// What the import accepts, and above all what it refuses. A wrong external name
// makes Crossplane take over another AWS resource, a missing one only creates a
// duplicate that AWS may refuse.
func TestDiscoveredNames(t *testing.T) {
	list := func(entries ...any) []any { return entries }
	foreign := func(entry any) any {
		return with(entry.(obj), obj{"tags": tags("other", entry.(obj)["tags"].(obj)["upbound.io/ctp-resource"].(string))})
	}
	untagged := func(entry any) any { return with(entry.(obj), obj{"tags": nil}) }
	route := func(destination, gateway, state string) any {
		return obj{"destinationCidrBlock": destination, "gatewayId": gateway, "state": state}
	}
	type names = map[string]string

	vpc := tagged("vpc", ec2ARN+"vpc/vpc-1")
	table := names{"rt": "rtb-1", "route": "rtb-1_0.0.0.0/0"}
	withTable := func(more names) names { maps.Copy(more, table); return more }

	type testCase struct {
		imported   obj
		parameters obj // changes
		observed   observations
		want       names
	}
	// ofSubnetA is a case where a route table has an association of the subnet A
	// that is refused.
	tableWith := func(association any) any { return routeTableEntry("rtb-1", obj{"associations": list(association)}) }
	ofSubnetA := func(routeTable any) testCase {
		want := names{subnetA: "subnet-1"}
		if owner, _ := routeTable.(obj)["tags"].(obj); owner["upbound.io/ctp-id"] == "my-ctp" {
			want = withTable(want)
		}
		return testCase{imported: obj{"subnets": list(subnetEntry("subnet-1", subnetA)), "routeTables": list(routeTable)}, want: want}
	}

	cases := map[string]testCase{
		"Everything": {
			imported: obj{"tagged": list(
				vpc,
				tagged("igw", ec2ARN+"internet-gateway/igw-1"),
				tagged("sg", ec2ARN+"security-group/sg-0ecce795575a1aef7"),
				tagged("k8gb-eip-0", ec2ARN+"elastic-ip/eipalloc-0"),
				tagged("k8gb-eip-10", ec2ARN+"elastic-ip/eipalloc-10"),
				tagged("lb-controller-pia", association("my-ctp-eks", "a-lb")),
				tagged("ebsCSIDriverPodIdentityAssociation", association("my-ctp-eks", "a-ebs")),
			)},
			want: names{
				"vpc": "vpc-1", "igw": "igw-1", "sg": "sg-0ecce795575a1aef7",
				"sgr-postgres": "sgrule-2141789600", "sgr-mysql": "sgrule-904911244",
				"k8gb-eip-0": "eipalloc-0", "k8gb-eip-10": "eipalloc-10",
				"lb-controller-pia": "a-lb", "ebsCSIDriverPodIdentityAssociation": "a-ebs",
			},
		},

		// The identity tag. The query's filter is no boundary: without one the
		// Tagging API reads the whole region.
		"ForeignIsRefused":  {imported: obj{"tagged": list(foreign(vpc))}},
		"ForeignIsIgnored":  {imported: obj{"tagged": list(foreign(tagged("vpc", ec2ARN+"vpc/vpc-2")), vpc)}, want: names{"vpc": "vpc-1"}},
		"UntaggedIsRefused": {imported: obj{"tagged": list(untagged(vpc))}},
		"EmptyIDOwnsNothing": {
			parameters: obj{"id": ""},
			imported: obj{
				"tagged":      list(obj{"arn": ec2ARN + "vpc/vpc-1", "tags": tags("", "vpc")}, obj{"arn": ec2ARN + "vpc/vpc-1", "tags": obj{"upbound.io/ctp-resource": "vpc"}}),
				"subnets":     list(obj{"subnetId": "subnet-1", "tags": obj{"upbound.io/ctp-resource": subnetA}}),
				"routeTables": list(obj{"routeTableId": "rtb-1", "tags": obj{"upbound.io/ctp-resource": "rt"}}),
			},
		},

		// The names. The value of the tag must not pick any other resource.
		"OtherResourceIsRefused": {imported: obj{"tagged": list(
			tagged("argocd-release", ec2ARN+"vpc/vpc-1"), tagged("oidc-provider", ec2ARN+"vpc/vpc-1"),
			tagged("sgr-mysql", ec2ARN+"security-group/sg-1"), tagged("", ec2ARN+"vpc/vpc-1"),
			tagged("k8gb-eip-", ec2ARN+"elastic-ip/eipalloc-1"), tagged("k8gb-eip-1x", ec2ARN+"elastic-ip/eipalloc-1"),
			tagged("xk8gb-eip-1", ec2ARN+"elastic-ip/eipalloc-1"),
		)}},
		// The Tagging API has deleted ones for hours.
		"SubnetAndRouteTableNeedADescribe": {imported: obj{"tagged": list(
			tagged(subnetA, ec2ARN+"subnet/subnet-1"), tagged("rt", ec2ARN+"route-table/rtb-1"),
		)}},

		// The type in the ARN.
		"OtherTypeIsRefused": {imported: obj{"tagged": list(
			tagged("vpc", ec2ARN+"subnet/subnet-1"), tagged("igw", ec2ARN+"vpc/vpc-1"), tagged("sg", ec2ARN+"vpc/vpc-1"),
			tagged("k8gb-eip-0", ec2ARN+"vpc/vpc-1"), tagged("lb-controller-pia", ec2ARN+"vpc/vpc-1"),
			tagged("lb-controller-pia", "arn:aws:ec2:eu-west-1:123456789012:podidentityassociation/my-ctp-eks/a-1"),
		)}},
		"OtherTypeIsIgnored": {imported: obj{"tagged": list(tagged("vpc", ec2ARN+"subnet/subnet-1"), vpc)}, want: names{"vpc": "vpc-1"}},
		"MalformedARN": {imported: obj{"tagged": list(
			tagged("vpc", ""), tagged("vpc", "vpc-1"), tagged("vpc", ec2ARN+"vpc"), tagged("vpc", ec2ARN+"vpc/"), tagged("vpc", "arn:aws:ec2:vpc/vpc-1"),
		)}},

		// Two candidates: one is dead, or an earlier run made a duplicate.
		"AmbiguousIsRefused": {imported: obj{"tagged": list(
			vpc, tagged("vpc", ec2ARN+"vpc/vpc-2"), tagged("igw", ec2ARN+"internet-gateway/igw-1"),
		)}, want: names{"igw": "igw-1"}},
		"AmbiguousSubnetIsRefused": {imported: obj{"subnets": list(
			subnetEntry("subnet-1", subnetA), subnetEntry("subnet-2", subnetA), subnetEntry("subnet-3", subnetB),
		)}, want: names{subnetB: "subnet-3"}},
		"AmbiguousRouteTableIsRefused": {imported: obj{"routeTables": list(routeTableEntry("rtb-1", nil), routeTableEntry("rtb-2", nil))}},

		// What is live vouches for a VPC and a gateway, but supplies neither.
		"LiveNarrowsTheTags": {
			imported: obj{
				"tagged": list(
					tagged("vpc", ec2ARN+"vpc/vpc-dead"), tagged("vpc", ec2ARN+"vpc/vpc-live"),
					tagged("igw", ec2ARN+"internet-gateway/igw-dead"), tagged("igw", ec2ARN+"internet-gateway/igw-live"),
				),
				"routeTables": list(routeTableEntry("rtb-1", obj{"routes": list(
					route("192.168.0.0/16", "local", "active"), route(anywhere, "igw-live", "active"),
				)})),
			},
			want: withTable(names{"vpc": "vpc-live", "igw": "igw-live"}),
		},
		"SubnetVouchesForItsVPC": {
			imported: obj{
				"tagged":  list(tagged("vpc", ec2ARN+"vpc/vpc-dead"), tagged("vpc", ec2ARN+"vpc/vpc-live")),
				"subnets": list(subnetEntry("subnet-1", subnetA)),
			},
			want: names{"vpc": "vpc-live", subnetA: "subnet-1"},
		},
		"OnlyADeadVPCIsRefused": {
			imported: obj{"tagged": list(tagged("vpc", ec2ARN+"vpc/vpc-dead")), "subnets": list(subnetEntry("subnet-1", subnetA))},
			want:     names{subnetA: "subnet-1"},
		},
		"LiveIsNoSource": {imported: obj{"subnets": list(subnetEntry("subnet-1", subnetA))}, want: names{subnetA: "subnet-1"}},
		"ForeignVouchesForNothing": {
			imported: obj{
				"tagged":      list(vpc, tagged("igw", ec2ARN+"internet-gateway/igw-1")),
				"subnets":     list(foreign(subnetEntry("subnet-1", subnetA))),
				"routeTables": list(foreign(routeTableEntry("rtb-1", obj{"routes": list(route(anywhere, "igw-live", "active"))}))),
			},
			want: names{"vpc": "vpc-1", "igw": "igw-1"},
		},
		"OnlyTheActiveDefaultRouteVouches": {
			imported: obj{
				"tagged": list(tagged("igw", ec2ARN+"internet-gateway/igw-1")),
				"routeTables": list(routeTableEntry("rtb-1", obj{"routes": list(
					route(anywhere, "igw-2", "blackhole"), route("10.0.0.0/8", "igw-3", "active"), route(anywhere, "nat-4", "active"),
				)})),
			},
			want: withTable(names{"igw": "igw-1"}),
		},

		// A live subnet, by a name that the Network composes.
		"SubnetClaimingAnotherResource": {
			imported: obj{"tagged": list(tagged("vpc", ec2ARN+"vpc/vpc-live")), "subnets": list(subnetEntry("subnet-1", "vpc"), subnetEntry("subnet-2", "rt"))},
			want:     names{"vpc": "vpc-live"},
		},
		"SubnetOfAnEarlierLayout": {imported: obj{"subnets": list(subnetEntry("subnet-1", "subnet-eu-west-1a-10-0-0-0-20-public"))}},
		"SubnetOfAnotherType":     {imported: obj{"subnets": list(subnetEntry("subnet-1", "subnet-eu-west-1a-192-168-0-0-19-private"))}},
		"ForeignSubnet":           {imported: obj{"subnets": list(foreign(subnetEntry("subnet-1", subnetA)))}},
		"SubnetOfTheParameters": {
			parameters: obj{"network": obj{"subnets": list(obj{"availabilityZone": "eu-west-1a", "cidrBlock": "10.0.0.0/20", "type": "public"})}},
			imported:   obj{"subnets": list(subnetEntry("subnet-1", "subnet-eu-west-1a-10-0-0-0-20-public"), subnetEntry("subnet-2", subnetA))},
			want:       names{"subnet-eu-west-1a-10-0-0-0-20-public": "subnet-1"},
		},
		"RouteTableClaimingAnotherResource": {imported: obj{"routeTables": list(routeTableEntry("rtb-1", obj{"tags": tags("my-ctp", "vpc")}))}},

		// An association, by its subnet.
		"Associations": {
			imported: obj{
				"subnets": list(subnetEntry("subnet-1", subnetA), subnetEntry("subnet-2", subnetB)),
				"routeTables": list(routeTableEntry("rtb-1", obj{"associations": list(
					associated("rtbassoc-1", "subnet-1"),
					with(associated("rtbassoc-2", "subnet-2"), obj{"state": ""}),
				)})),
			},
			want: withTable(names{subnetA: "subnet-1", subnetB: "subnet-2", rtaA: "rtbassoc-1", rtaB: "rtbassoc-2"}),
		},
		// Importing the main one makes the VPC undeletable.
		"MainAssociationIsRefused": {
			imported: obj{
				"subnets":     list(subnetEntry("subnet-1", subnetA)),
				"routeTables": list(routeTableEntry("rtb-1", obj{"associations": list(with(associated("rtbassoc-main", "subnet-1"), obj{"main": true}))})),
			},
			want: withTable(names{subnetA: "subnet-1"}),
		},
		"MainAssociationIsIgnored": {
			imported: obj{
				"subnets": list(subnetEntry("subnet-1", subnetA)),
				"routeTables": list(routeTableEntry("rtb-1", obj{"associations": list(
					with(associated("rtbassoc-main", "subnet-1"), obj{"main": true}), associated("rtbassoc-1", "subnet-1"),
				)})),
			},
			want: withTable(names{subnetA: "subnet-1", rtaA: "rtbassoc-1"}),
		},
		// Importing it would point the subnet at another route table.
		"AssociationOfAForeignRouteTable":   ofSubnetA(foreign(routeTableEntry("rtb-1", obj{"associations": list(associated("rtbassoc-1", "subnet-1"))}))),
		"AssociationOfAnUntaggedRouteTable": ofSubnetA(untagged(routeTableEntry("rtb-1", obj{"associations": list(associated("rtbassoc-1", "subnet-1"))}))),
		// Each alone, since two would be refused as ambiguous.
		"AssociationDisassociating": ofSubnetA(tableWith(with(associated("rtbassoc-1", "subnet-1"), obj{"state": "disassociating"}))),
		"AssociationDisassociated":  ofSubnetA(tableWith(with(associated("rtbassoc-1", "subnet-1"), obj{"state": "disassociated"}))),
		"AssociationFailed":         ofSubnetA(tableWith(with(associated("rtbassoc-1", "subnet-1"), obj{"state": "failed"}))),
		"AssociationWithoutID":      ofSubnetA(tableWith(associated("", "subnet-1"))),
		"AssociationOfNoSubnet":     ofSubnetA(tableWith(associated("rtbassoc-1", ""))),
		"AssociationOfOtherSubnet":  ofSubnetA(tableWith(associated("rtbassoc-1", "subnet-unknown"))),
		"AmbiguousAssociationIsRefused": {
			imported: obj{
				"subnets":     list(subnetEntry("subnet-1", subnetA)),
				"routeTables": list(routeTableEntry("rtb-1", obj{"associations": list(associated("rtbassoc-1", "subnet-1"), associated("rtbassoc-2", "subnet-1"))})),
			},
			want: withTable(names{subnetA: "subnet-1"}),
		},

		// The cluster of a pod identity association. Deterministic names make it
		// known before the EKS reports it.
		"AssociationOfAnotherClusterIsIgnored": {
			imported: obj{"tagged": list(
				tagged("lb-controller-pia", association("old", "a-old")), tagged("lb-controller-pia", association("my-ctp-eks", "a-live")),
			)},
			want: names{"lb-controller-pia": "a-live"},
		},
		"AssociationOfAnotherClusterIsRefused": {
			imported: obj{"tagged": list(tagged("lb-controller-pia", association("old", "a-old")))},
		},
		"AssociationOfAnUnknownCluster": {
			parameters: obj{"naming": "Generated"},
			imported:   obj{"tagged": list(tagged("lb-controller-pia", association("any", "a-1")))},
			want:       names{"lb-controller-pia": "a-1"},
		},
		"ReportedClusterGoesFirst": {
			observed: observations{keyCluster: obj{
				"apiVersion": platformAPI, "kind": "EKS",
				"status": obj{"eks": obj{"clusterArn": "arn:aws:eks:eu-west-1::cluster/real"}},
			}},
			imported: obj{"tagged": list(
				tagged("lb-controller-pia", association("my-ctp-eks", "a-derived")), tagged("lb-controller-pia", association("real", "a-real")),
			)},
			want: names{"lb-controller-pia": "a-real"},
		},

		// These need no query, but an import.
		"DerivedNames": {
			observed: settled(),
			imported: obj{"tagged": list()},
			want: names{
				"oidc-provider":            "arn:aws:iam::123456789012:oidc-provider/oidc.eks.eu-west-1.amazonaws.com/id/ABC123XYZ",
				"backup-policy-attachment": "my-ctp-backup-irsa/arn:aws:iam::123456789012:policy/my-ctp-backup-s3",
				"lb-controller-attach":     "my-ctp-lb-controller/arn:aws:iam::123456789012:policy/my-ctp-lb-controller",
			},
		},
		"NothingWithoutAnImport": {observed: settled()},
		"NothingFromAnEmptyOne":  {observed: settled(), imported: obj{}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			o := options{observed: tc.observed}
			if tc.imported != nil {
				o.context = obj{"import": tc.imported}
			}
			in, err := newInput(requestFor(t, with(everything(), tc.parameters), o), noon)
			if err != nil {
				t.Fatal(err)
			}
			got := in.discoveredNames
			if len(got) == 0 {
				got = nil
			}
			if diff := cmp.Diff(tc.want, got); diff != "" {
				t.Errorf("external names (-want +got):\n%s", diff)
			}
		})
	}
}

// Both groups have rules in AWS with these ids. The first is below 2^31, those of
// the second are above: a checksum that wraps to a signed int differs only there.
func TestSecurityGroupRuleName(t *testing.T) {
	cases := map[string]struct{ group, rule, want string }{
		"Below2^31":      {"sg-0ecce795575a1aef7", "sgr-postgres", "sgrule-2141789600"},
		"Above2^31":      {"sg-0e6804c3dc226be29", "sgr-postgres", "sgrule-3302807844"},
		"Above2^31MySQL": {"sg-0e6804c3dc226be29", "sgr-mysql", "sgrule-2392464648"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := legacySecurityGroupRules[tc.rule].externalName(tc.group); got != tc.want {
				t.Errorf("want %s, got %s", tc.want, got)
			}
		})
	}
}

// The external name that a resource has goes first, then the discovered one.
// Without either, none is set.
func TestExternalNames(t *testing.T) {
	importedEIP := obj{"import": obj{"tagged": []any{tagged("k8gb-eip-0", ec2ARN+"elastic-ip/eipalloc-found")}}}
	existing := func(key resource.Name, name string) observations {
		o := settled()
		o[key]["metadata"] = obj{"name": "x", "annotations": obj{externalNameAnnotation: name}}
		return o
	}
	cases := map[string]struct {
		key      resource.Name
		observed observations
		context  obj
		want     any
	}{
		"Discovered":            {keyK8gbEIP(0), nil, importedEIP, "eipalloc-found"},
		"ExistingGoesFirst":     {keyK8gbEIP(0), existing(keyK8gbEIP(0), "eipalloc-has"), importedEIP, "eipalloc-has"},
		"ExistingWithoutImport": {keyK8gbEIP(0), existing(keyK8gbEIP(0), "eipalloc-has"), nil, "eipalloc-has"},
		"None":                  {keyK8gbEIP(0), settled(), nil, nil},
		"Association":           {keyLBControllerPodIdentity, existing(keyLBControllerPodIdentity, "a-1"), nil, "a-1"},
		"LBAttachment":          {keyLBControllerAttachment, existing(keyLBControllerAttachment, "r/p"), nil, "r/p"},
		"BackupAttachment":      {keyBackupPolicyAttachment, existing(keyBackupPolicyAttachment, "r/p"), nil, "r/p"},
		"OIDCProvider":          {keyOIDCProvider, existing(keyOIDCProvider, "arn"), nil, "arn"},
		// Its name in Kubernetes is its name in AWS.
		"RoleIsNotImported": {keyBackupRole, existing(keyBackupRole, "role"), nil, nil},
		// These are fixed: the name of the Helm release, and the bucket.
		"HelmRelease": {keyArgoCDRelease, existing(keyArgoCDRelease, "another"), nil, "argocd"},
		"Bucket":      {keyBackupBucket, existing(keyBackupBucket, "another"), nil, "my-ctp-backups"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed, context: tc.context})
			if got := annotation(rsp, tc.key, externalNameAnnotation); got != tc.want {
				t.Errorf("external name of %s: want %v, got %v", tc.key, tc.want, got)
			}
		})
	}
}

// The Network and the EKS get only names they know: any other aborts them.
func TestHandedOnExternalNames(t *testing.T) {
	const ebs = "ebsCSIDriverPodIdentityAssociation"
	imported := obj{"import": obj{
		"tagged": []any{
			tagged("vpc", ec2ARN+"vpc/vpc-live"), tagged(ebs, association("my-ctp-eks", "a-ebs")),
			tagged("k8gb-eip-0", ec2ARN+"elastic-ip/eipalloc-0"),
		},
		"subnets": []any{subnetEntry("subnet-1", subnetA)},
	}}
	before := settled()
	before[keyNetwork]["spec"] = obj{"parameters": obj{"externalNames": obj{"vpc": "vpc-old", subnetB: "subnet-old", "subnet-gone": "x"}}}
	before[keyCluster]["spec"] = obj{"parameters": obj{"externalNames": obj{ebs: "a-old", "unknown": "x"}}}

	cases := map[string]struct {
		observed         observations
		context          obj
		network, cluster any
	}{
		"Discovered": {nil, imported, obj{"vpc": "vpc-live", subnetA: "subnet-1"}, obj{ebs: "a-ebs"}},
		// Left out, they would be deleted from the spec.
		"KeptWithoutAnImport": {before, nil, obj{"vpc": "vpc-old", subnetB: "subnet-old"}, obj{ebs: "a-old"}},
		// The import alone decides, or a dead identifier would be set for good.
		"NotKeptWithAnImport": {before, imported, obj{"vpc": "vpc-live", subnetA: "subnet-1"}, obj{ebs: "a-ebs"}},
		"None":                {settled(), nil, nil, nil},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			rsp := run(t, everything(), options{observed: tc.observed, context: tc.context})
			if diff := cmp.Diff(tc.network, at(rsp, keyNetwork, "spec", "parameters", "externalNames")); diff != "" {
				t.Errorf("Network (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.cluster, at(rsp, keyCluster, "spec", "parameters", "externalNames")); diff != "" {
				t.Errorf("EKS (-want +got):\n%s", diff)
			}
		})
	}
}

// In the step ahead of the queries the function only writes their filters.
func TestImportFilters(t *testing.T) {
	filters := obj{
		"tagged": []any{obj{"name": "upbound.io/ctp-id", "values": []any{"my-ctp"}}},
		"ec2":    []any{obj{"name": "tag:upbound.io/ctp-id", "values": []any{"my-ctp"}}},
	}
	cases := map[string]struct {
		changes  obj
		context  obj
		want     any // the context
		wantFail []string
	}{
		"NoContext": {want: obj{"import": obj{"filters": filters}}},
		"KeepsTheContext": {
			context: obj{"other": obj{"a": "b"}, "import": obj{"tagged": []any{"x"}, "filters": "old"}},
			want:    obj{"other": obj{"a": "b"}, "import": obj{"tagged": []any{"x"}, "filters": filters}},
		},
		"Generated": {
			changes: obj{"naming": "Generated"}, context: obj{"a": "b"}, want: obj{"a": "b"},
			wantFail: []string{"import requires spec.parameters.naming: Deterministic"},
		},
		"NoNaming": {
			changes: obj{"naming": nil}, context: obj{"a": "b"}, want: obj{"a": "b"},
			wantFail: []string{"import requires spec.parameters.naming: Deterministic"},
		},
		"EmptyID": {
			changes: obj{"id": ""}, context: obj{"a": "b"}, want: obj{"a": "b"},
			wantFail: []string{"cannot derive import filters: spec.parameters.id is empty"},
		},
		"NoID": {
			changes: obj{"id": nil}, context: obj{"a": "b"}, want: obj{"a": "b"},
			wantFail: []string{"cannot derive import filters: spec.parameters.id is empty"},
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			req := requestFor(t, with(everything(), tc.changes), options{observed: settled(), context: tc.context})
			req.Input = protoResource(t, obj{"apiVersion": "ctp.fn.crossplane.io/v1alpha1", "kind": "ImportFilters"}).GetResource()
			earlier := func() *fnv1.State {
				return &fnv1.State{Resources: map[string]*fnv1.Resource{"earlier": protoResource(t, obj{"kind": "ConfigMap"})}}
			}
			req.Desired = earlier()
			rsp := runAt(t, noon, req)
			if diff := cmp.Diff(tc.wantFail, messages(rsp, fnv1.Severity_SEVERITY_FATAL)); diff != "" {
				t.Errorf("fatal results (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(tc.want, any(rsp.GetContext().AsMap())); diff != "" {
				t.Errorf("context (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(earlier(), rsp.GetDesired(), protocmp.Transform()); diff != "" {
				t.Errorf("desired state (-want +got):\n%s", diff)
			}
			if rsp.GetRequirements() != nil {
				t.Errorf("requirements: want none, got %v", rsp.GetRequirements())
			}
		})
	}
}
