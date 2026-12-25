package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/go-logr/logr"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/fahrimert/kube-verdict-2/internal/install"
)

// installFlags parses the flags of the commands that work on an installation.
func installFlags(command string, args []string, stdout, stderr io.Writer) (install.Config, []string, error) {
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(stderr)
	name := flags.String("name", "local", "name of the installation, part of its cluster names")
	clusters := sandboxFlags(flags, stdout)
	err := flags.Parse(args)
	return install.Config{Clusters: *clusters, Name: *name}, flags.Args(), err
}

func installOperator(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, rest, err := installFlags("install", args, stdout, stderr)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("unexpected argument %q", rest[0])
	}
	// Without this, the library prints a stack trace about its unused log.
	log.SetLogger(logr.Discard())
	kubeconfig, err := install.Install(ctx, cfg)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(stdout, `the operator is running

load the image to test:  kube-verdict-2 load-image IMAGE
start a run:             kubectl --kubeconfig %[1]q apply -f FILE
see the verdict:         kubectl --kubeconfig %[1]q get validationruns
`, kubeconfig)
	return nil
}

func uninstallOperator(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, rest, err := installFlags("uninstall", args, stdout, stderr)
	if err != nil {
		return err
	}
	if len(rest) > 0 {
		return fmt.Errorf("unexpected argument %q", rest[0])
	}
	found, err := install.Uninstall(ctx, cfg)
	if err == nil && !found {
		_, _ = fmt.Fprintf(stdout, "there is no installation named %q\n", cfg.Name)
	}
	return err
}

func loadImage(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cfg, images, err := installFlags("load-image", args, stdout, stderr)
	if err != nil {
		return err
	}
	if len(images) != 1 {
		return errors.New("name exactly one image")
	}
	return install.LoadImage(ctx, cfg, images[0])
}
