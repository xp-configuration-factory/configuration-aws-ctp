package main

import (
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	"github.com/crossplane/function-sdk-go/errors"
	fnv1 "github.com/crossplane/function-sdk-go/proto/v1"
	"github.com/crossplane/function-sdk-go/request"

	awsv1alpha1 "dev.upbound.io/models/io/upbound/platform/aws/v1alpha1"
)

// importContextKey is the context key that the import Composition's steps share.
const importContextKey = "import"

// preparesImportFilters reports whether the pipeline step runs the function
// ahead of the queries of the import Composition, to derive their filters.
func preparesImportFilters(req *fnv1.RunFunctionRequest) bool {
	return req.GetInput().GetFields()["kind"].GetStringValue() == "ImportFilters"
}

// importContextWithFilters is the import context with the filters for the
// queries. The queries add their results beside them.
func importContextWithFilters(req *fnv1.RunFunctionRequest) (*structpb.Value, error) {
	oxr, err := request.GetObservedCompositeResource(req)
	if err != nil {
		return nil, errors.Wrap(err, "cannot get observed composite resource")
	}
	p, err := readParameters(oxr)
	if err != nil {
		return nil, err
	}
	// Under Generated the EKS cluster, its node group and the IAM roles get
	// random names, so every new start would build a second EKS cluster beside
	// the imported network.
	if p.naming != string(awsv1alpha1.ControlPlaneSpecParametersNamingDeterministic) {
		return nil, errors.New("import requires spec.parameters.naming: Deterministic")
	}
	// The XRD rules an empty id out. An error rather than no filters: without
	// filters the tag query reads the whole region.
	if p.id == "" {
		return nil, errors.New("cannot derive import filters: spec.parameters.id is empty")
	}

	imported := &structpb.Struct{Fields: map[string]*structpb.Value{}}
	if found := req.GetContext().GetFields()[importContextKey].GetStructValue(); found != nil {
		imported = proto.Clone(found).(*structpb.Struct)
		if imported.Fields == nil {
			imported.Fields = map[string]*structpb.Value{}
		}
	}
	filters, err := structpb.NewValue(importFilters(p.id))
	if err != nil {
		return nil, errors.Wrap(err, "cannot convert import filters")
	}
	imported.Fields["filters"] = filters
	return structpb.NewStructValue(imported), nil
}

// importFilters select the AWS resources of one control plane. The two APIs
// need different shapes for that: the Tagging API filters by the bare tag key,
// EC2 by a fixed vocabulary in which a tag is "tag:<key>". They are derived from
// the id and not configured, so a filter that isn't limited to this control
// plane can't be written at all.
func importFilters(id string) map[string]any {
	return map[string]any{
		"tagged": []any{map[string]any{"name": ctpIDTag, "values": []any{id}}},
		"ec2":    []any{map[string]any{"name": "tag:" + ctpIDTag, "values": []any{id}}},
	}
}
