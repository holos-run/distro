// Command temporal-hello-worker is the sample Temporal worker of
// docs/temporal.md, which the Temporal milestone tests run on shipyard.
//
// It registers two workflow types, Hello and SlowHello, and one activity,
// SayHello, on the task queue "hello". It starts no workflows: a client
// elsewhere (the temporal CLI or the web UI) starts them.
//
// It runs two ways:
//
//   - Under temporal-worker-controller, from a WorkerDeployment. The
//     controller sets TEMPORAL_ADDRESS, TEMPORAL_NAMESPACE,
//     TEMPORAL_DEPLOYMENT_NAME, TEMPORAL_WORKER_BUILD_ID, TEMPORAL_TLS and
//     TEMPORAL_TLS_SERVER_CA_CERT_PATH, and mounts the Connection's Secret at
//     /etc/temporal/tls-ca. The worker turns on worker versioning with the
//     deployment name and build ID, and reads the token from
//     /etc/temporal/tls-ca/token.
//   - As a plain Deployment, with TEMPORAL_ADDRESS, TEMPORAL_NAMESPACE,
//     TEMPORAL_TOKEN_FILE and TEMPORAL_CA_FILE set by hand. With no deployment
//     name or build ID, versioning stays off.
//
// It never uses TEMPORAL_API_KEY: the controller sets it from the token once,
// when the pod starts, and the token expires in 15 minutes. The token file,
// which the kubelet keeps current, is read again for every call.
package main

import (
	"cmp"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"strings"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	tlog "go.temporal.io/sdk/log"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"
)

const (
	taskQueue = "hello"

	// controllerTokenFile is where the token is under temporal-worker-controller:
	// it mounts the Connection's tls.caCertSecretRef Secret at /etc/temporal/tls-ca,
	// and on this platform that Secret, <claim>-temporal-token, holds both
	// ca.crt and token.
	controllerTokenFile = "/etc/temporal/tls-ca/token"
)

// Hello is the workflow. Its registered type name is "Hello".
func Hello(ctx workflow.Context, name string) (string, error) {
	info := workflow.GetInfo(ctx)
	workflow.GetLogger(ctx).Info("workflow Hello started",
		"workflowID", info.WorkflowExecution.ID, "runID", info.WorkflowExecution.RunID, "name", name)

	greeting, err := sayHello(ctx, name)
	if err != nil {
		return "", err
	}

	workflow.GetLogger(ctx).Info("workflow Hello completed",
		"workflowID", info.WorkflowExecution.ID, "result", greeting)
	return greeting, nil
}

// SlowHelloInput is SlowHello's input, such as {"name": "ramp", "sleep": "10m"}.
type SlowHelloInput struct {
	Name string `json:"name"`
	// Sleep is a Go duration, such as "10m" or "90s".
	Sleep string `json:"sleep"`
}

// SlowHello is Hello with a durable timer first, so that a run stays open
// across a rollout. Its registered type name is "SlowHello".
func SlowHello(ctx workflow.Context, in SlowHelloInput) (string, error) {
	info := workflow.GetInfo(ctx)
	d, err := time.ParseDuration(in.Sleep)
	if err != nil {
		return "", fmt.Errorf("sleep %q is not a Go duration: %w", in.Sleep, err)
	}
	workflow.GetLogger(ctx).Info("workflow SlowHello started",
		"workflowID", info.WorkflowExecution.ID, "runID", info.WorkflowExecution.RunID,
		"name", in.Name, "sleep", d.String())

	if err := workflow.Sleep(ctx, d); err != nil {
		return "", err
	}

	greeting, err := sayHello(ctx, in.Name)
	if err != nil {
		return "", err
	}

	workflow.GetLogger(ctx).Info("workflow SlowHello completed",
		"workflowID", info.WorkflowExecution.ID, "result", greeting)
	return greeting, nil
}

func sayHello(ctx workflow.Context, name string) (string, error) {
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
	})
	var greeting string
	err := workflow.ExecuteActivity(ctx, SayHello, name).Get(ctx, &greeting)
	return greeting, err
}

// SayHello is the activity. It returns "Hello, <name>!".
func SayHello(ctx context.Context, name string) (string, error) {
	info := activity.GetInfo(ctx)
	greeting := fmt.Sprintf("Hello, %s!", name)
	activity.GetLogger(ctx).Info("activity SayHello executed",
		"workflowID", info.WorkflowExecution.ID, "attempt", info.Attempt, "name", name, "result", greeting)
	return greeting, nil
}

type config struct {
	address    string
	serverName string
	namespace  string
	tokenFile  string
	caFile     string
	// deploymentName and buildID are set together, by the controller, or not
	// at all.
	deploymentName string
	buildID        string
}

func (c config) versioned() bool { return c.deploymentName != "" }

func loadConfig() (config, error) {
	c := config{
		address:        os.Getenv("TEMPORAL_ADDRESS"),
		namespace:      os.Getenv("TEMPORAL_NAMESPACE"),
		tokenFile:      os.Getenv("TEMPORAL_TOKEN_FILE"),
		caFile:         cmp.Or(os.Getenv("TEMPORAL_CA_FILE"), os.Getenv("TEMPORAL_TLS_SERVER_CA_CERT_PATH")),
		serverName:     os.Getenv("TEMPORAL_TLS_SERVER_NAME"),
		deploymentName: os.Getenv("TEMPORAL_DEPLOYMENT_NAME"),
		buildID:        os.Getenv("TEMPORAL_WORKER_BUILD_ID"),
	}
	if (c.deploymentName == "") != (c.buildID == "") {
		return c, errors.New("set both TEMPORAL_DEPLOYMENT_NAME and TEMPORAL_WORKER_BUILD_ID, or neither")
	}
	if c.tokenFile == "" && c.versioned() {
		c.tokenFile = controllerTokenFile
	}
	var missing []string
	for _, kv := range []struct{ k, v string }{
		{"TEMPORAL_ADDRESS", c.address},
		{"TEMPORAL_NAMESPACE", c.namespace},
		{"TEMPORAL_TOKEN_FILE", c.tokenFile},
		{"TEMPORAL_CA_FILE or TEMPORAL_TLS_SERVER_CA_CERT_PATH", c.caFile},
	} {
		if kv.v == "" {
			missing = append(missing, kv.k)
		}
	}
	if len(missing) > 0 {
		return c, fmt.Errorf("missing required environment variables: %s", strings.Join(missing, ", "))
	}
	host, _, err := net.SplitHostPort(c.address)
	if err != nil {
		return c, fmt.Errorf("TEMPORAL_ADDRESS %q must be host:port: %w", c.address, err)
	}
	if c.serverName == "" {
		c.serverName = host
	}
	return c, nil
}

// readToken reads the access token from path. It runs on every dial and RPC,
// so a token the platform refreshes in the file is used without a restart.
func readToken(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read token file: %w", err)
	}
	tok := strings.TrimSpace(string(b))
	if tok == "" {
		return "", errors.New("token file is empty")
	}
	return tok, nil
}

func tlsConfig(c config) (*tls.Config, error) {
	pem, err := os.ReadFile(c.caFile)
	if err != nil {
		return nil, fmt.Errorf("read CA file: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("CA file %s holds no PEM certificates", c.caFile)
	}
	return &tls.Config{RootCAs: pool, ServerName: c.serverName, MinVersion: tls.VersionTLS12}, nil
}

func workerOptions(c config) worker.Options {
	var opts worker.Options
	if c.versioned() {
		opts.DeploymentOptions = worker.DeploymentOptions{
			UseVersioning: true,
			Version: worker.WorkerDeploymentVersion{
				DeploymentName: c.deploymentName,
				BuildID:        c.buildID,
			},
		}
	}
	return opts
}

func run(logger *slog.Logger) error {
	c, err := loadConfig()
	if err != nil {
		return err
	}
	// Fail early with a clear message if the token is not readable yet.
	if _, err := readToken(c.tokenFile); err != nil {
		return fmt.Errorf("token file %s: %w", c.tokenFile, err)
	}
	tc, err := tlsConfig(c)
	if err != nil {
		return err
	}

	logger.Info("starting temporal worker",
		"address", c.address, "serverName", c.serverName, "namespace", c.namespace,
		"taskQueue", taskQueue, "tokenFile", c.tokenFile, "caFile", c.caFile,
		"versioned", c.versioned(), "deploymentName", c.deploymentName, "buildID", c.buildID)

	cl, err := client.Dial(client.Options{
		HostPort:  c.address,
		Namespace: c.namespace,
		Logger:    tlog.NewStructuredLogger(logger),
		Credentials: client.NewAPIKeyDynamicCredentials(func(context.Context) (string, error) {
			return readToken(c.tokenFile)
		}),
		ConnectionOptions: client.ConnectionOptions{TLS: tc},
	})
	if err != nil {
		return fmt.Errorf("dial temporal at %s: %w", c.address, err)
	}
	defer cl.Close()

	w := worker.New(cl, taskQueue, workerOptions(c))
	// Pinned: a run stays on the build it started on until it closes, so a
	// rollout never replays it on other code. Without versioning the behavior
	// is not sent, and these options change nothing.
	w.RegisterWorkflowWithOptions(Hello, workflow.RegisterOptions{
		Name: "Hello", VersioningBehavior: workflow.VersioningBehaviorPinned,
	})
	w.RegisterWorkflowWithOptions(SlowHello, workflow.RegisterOptions{
		Name: "SlowHello", VersioningBehavior: workflow.VersioningBehaviorPinned,
	})
	w.RegisterActivityWithOptions(SayHello, activity.RegisterOptions{Name: "SayHello"})

	logger.Info("polling", "address", c.address, "namespace", c.namespace, "taskQueue", taskQueue)
	return w.Run(worker.InterruptCh())
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("worker failed", "err", err)
		fmt.Fprintln(os.Stderr, "usage: set TEMPORAL_ADDRESS (host:port), TEMPORAL_NAMESPACE, "+
			"TEMPORAL_CA_FILE or TEMPORAL_TLS_SERVER_CA_CERT_PATH (PEM CA bundle), and "+
			"TEMPORAL_TOKEN_FILE (access token file, read again for every call; "+
			"defaults to "+controllerTokenFile+" when TEMPORAL_DEPLOYMENT_NAME is set). "+
			"TEMPORAL_DEPLOYMENT_NAME and TEMPORAL_WORKER_BUILD_ID, set together, turn on worker versioning.")
		os.Exit(1)
	}
}
