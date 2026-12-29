package main

import (
	"k8s.io/utils/ptr"

	"github.com/crossplane/function-sdk-go/resource"

	helmv1beta1 "dev.upbound.io/models/io/crossplane/m/helm/v1beta1"
)

// podAutoscaler is the Vertical Pod Autoscaler for UXP's providers, and the
// metrics-server that it needs.
type podAutoscaler struct{ noValidate }

func (podAutoscaler) Build(in *input) (built, error) {
	if !in.vpa.enabled {
		return built{}, nil
	}
	kubeSystem := func(c *helmv1beta1.ReleaseSpecForProviderChart) *helmv1beta1.Release {
		return release(in, nil, &helmv1beta1.ReleaseSpecForProvider{
			Chart:               c,
			Namespace:           ptr.To("kube-system"),
			SkipCreateNamespace: ptr.To(false),
			Wait:                ptr.To(true),
		})
	}
	models := map[resource.Name]any{
		keyVPARelease:           kubeSystem(chart("vpa", "https://charts.fairwinds.com/stable", vpaVersion)),
		keyMetricsServerRelease: kubeSystem(chart("metrics-server", "https://kubernetes-sigs.github.io/metrics-server/", metricsServerVersion)),
	}
	messages := gate(in, models, in.licensed, licenseReady, keyVPARelease, keyMetricsServerRelease)
	resources, err := toComposedResources(in, models)
	return built{resources: resources, messages: messages}, err
}
