// Command manager runs the EvalGate Kubernetes controller.
package main

import (
	"flag"
	"os"

	batchv1 "k8s.io/api/batch/v1"
	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/discovery"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	apiv1alpha1 "evalgate.northlift.dev/api/v1alpha1"
	"evalgate.northlift.dev/internal/controller"
)

var version = "dev"

var scheme = runtime.NewScheme()

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(apiv1alpha1.AddToScheme(scheme))
	utilruntime.Must(batchv1.AddToScheme(scheme))
}

func main() {
	var (
		metricsAddr      string
		probeAddr        string
		workerImage      string
		workerPullPolicy string
		workerSA         string
		watchNamespace   string
		maxConcurrent    int
		jobRetention     int
		evaluatorVersion string
	)
	flag.StringVar(&metricsAddr, "metrics-bind-address", ":8080", "Address for the Prometheus metrics endpoint.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "Address for liveness and readiness probes.")
	flag.StringVar(&workerImage, "worker-image", os.Getenv("EVALGATE_WORKER_IMAGE"), "Allowlisted worker/candidate evaluator image reference.")
	flag.StringVar(&workerPullPolicy, "worker-image-pull-policy", "IfNotPresent", "Image pull policy for execution worker Pods (Always, IfNotPresent or Never).")
	flag.StringVar(&workerSA, "worker-service-account", "evalgate-worker", "Dedicated service account for evaluation worker Pods.")
	flag.StringVar(&watchNamespace, "watch-namespace", os.Getenv("POD_NAMESPACE"), "Single namespace this controller reconciles.")
	flag.IntVar(&maxConcurrent, "max-concurrent-evaluations", 1, "Maximum active evaluation Jobs in the namespace.")
	flag.IntVar(&jobRetention, "job-retention-seconds", 300, "TTL after a completed Job before Kubernetes garbage-collects it.")
	flag.StringVar(&evaluatorVersion, "evaluator-version", version, "Evaluator implementation version recorded in evidence.")
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseDevMode(false)))
	log := ctrl.Log.WithName("evalgate")

	if workerImage == "" {
		log.Error(nil, "worker-image is required")
		os.Exit(1)
	}
	if workerPullPolicy != "Always" && workerPullPolicy != "IfNotPresent" && workerPullPolicy != "Never" {
		log.Error(nil, "worker-image-pull-policy must be Always, IfNotPresent or Never")
		os.Exit(1)
	}
	if watchNamespace == "" {
		log.Error(nil, "watch-namespace is required")
		os.Exit(1)
	}
	if maxConcurrent < 1 {
		log.Error(nil, "max-concurrent-evaluations must be at least 1")
		os.Exit(1)
	}
	if jobRetention < 0 {
		log.Error(nil, "job-retention-seconds must not be negative")
		os.Exit(1)
	}

	cfg := ctrl.GetConfigOrDie()
	discoveryClient, err := discovery.NewDiscoveryClientForConfig(cfg)
	if err != nil {
		log.Error(err, "unable to create discovery client")
		os.Exit(1)
	}
	serverVersion, err := discoveryClient.ServerVersion()
	if err != nil {
		log.Error(err, "unable to discover Kubernetes server version")
		os.Exit(1)
	}

	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme: scheme,
		Metrics: metricsserver.Options{
			BindAddress: metricsAddr,
		},
		HealthProbeBindAddress: probeAddr,
		Cache: cache.Options{
			DefaultNamespaces: map[string]cache.Config{watchNamespace: {}},
		},
		LeaderElection: false,
	})
	if err != nil {
		log.Error(err, "unable to create controller manager")
		os.Exit(1)
	}

	reconciler := &controller.Reconciler{
		Client:    mgr.GetClient(),
		APIReader: mgr.GetAPIReader(),
		Scheme:    mgr.GetScheme(),
		Config: controller.Config{
			WorkerImage:              workerImage,
			WorkerImagePullPolicy:    workerPullPolicy,
			WorkerServiceAccount:     workerSA,
			WatchNamespace:           watchNamespace,
			MaxConcurrentEvaluations: maxConcurrent,
			JobRetentionSeconds:      int32(jobRetention),
			EvaluatorVersion:         evaluatorVersion,
			KubernetesVersion:        serverVersion.GitVersion,
			ControllerVersion:        version,
		},
	}
	if err := reconciler.SetupWithManager(mgr); err != nil {
		log.Error(err, "unable to create controller")
		os.Exit(1)
	}
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		log.Error(err, "unable to add health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		log.Error(err, "unable to add ready check")
		os.Exit(1)
	}

	log.Info("starting EvalGate controller",
		"version", version,
		"kubernetesVersion", serverVersion.GitVersion,
		"watchNamespace", watchNamespace,
		"workerImage", workerImage,
		"maxConcurrentEvaluations", maxConcurrent,
	)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		log.Error(err, "controller manager exited with error")
		os.Exit(1)
	}
}
