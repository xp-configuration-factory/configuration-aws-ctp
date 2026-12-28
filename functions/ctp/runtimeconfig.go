package main

import "github.com/crossplane/function-sdk-go/resource"

// runtimeConfig tells UXP which features its packages can use. There is one
// UpboundRuntimeConfig for all of them.
type runtimeConfig struct{ noValidate }

func (runtimeConfig) Build(in *input) (built, error) {
	if !in.vpa.enabled && !in.knative.enabled {
		return built{}, nil
	}
	var capabilities []any
	spec := map[string]any{}
	if in.vpa.enabled && in.deployed[keyVPARelease] {
		capabilities = append(capabilities, "ProviderVPA")
		if template := autoscalerTemplate(in.vpa); template != nil {
			spec["verticalPodAutoscalerTemplate"] = template
		}
	}
	if in.knative.enabled && in.knativeServes {
		capabilities = append(capabilities, "FunctionKnativeRuntime")
	}
	if len(capabilities) == 0 {
		return built{messages: []string{"upbound-runtime-config: composed once vpa-release is deployed or knative-serving-cr serves"}}, nil
	}
	spec["capabilities"] = capabilities
	resources, err := toComposedResources(in, map[resource.Name]any{
		keyRuntimeConfig: object(in, map[string]any{
			"apiVersion": "pkg.upbound.io/v1beta1",
			"kind":       "UpboundRuntimeConfig",
			"metadata":   map[string]any{"name": "default"},
			"spec":       spec,
		}),
	})
	return built{resources: resources}, err
}

// autoscalerTemplate has the bounds for what UXP's VerticalPodAutoscalers give
// each container of a provider. It is nil without any.
func autoscalerTemplate(p autoscalingParameters) map[string]any {
	policy := map[string]any{}
	if len(p.minAllowed) > 0 {
		policy["minAllowed"] = p.minAllowed
	}
	if len(p.maxAllowed) > 0 {
		policy["maxAllowed"] = p.maxAllowed
	}
	if len(policy) == 0 {
		return nil
	}
	policy["containerName"] = "*"
	return map[string]any{"spec": map[string]any{
		// The CRD requires a target. This is the one in UXP's documentation: UXP
		// makes an autoscaler per provider and puts that one's Deployment here.
		"targetRef":      map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "name": "provider"},
		"resourcePolicy": map[string]any{"containerPolicies": []any{policy}},
	}}
}
