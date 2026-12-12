package dockerdisp

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
)

type Dispatcher struct {
	cli         *client.Client
	networkName string
}

type RunRequest struct {
	ContainerName string
	Image         string
	Port          int
	Env           map[string]string
}

type RunResult struct {
	ContainerID string
	ContainerIP string
	TargetURL   string
}

func New(networkName string) (*Dispatcher, error) {
	if strings.TrimSpace(networkName) == "" {
		networkName = "mcp_net"
	}

	cli, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}

	return &Dispatcher{
		cli:         cli,
		networkName: networkName,
	}, nil
}

func (d *Dispatcher) Close() error {
	if d == nil || d.cli == nil {
		return nil
	}
	return d.cli.Close()
}

func (d *Dispatcher) RunContainer(ctx context.Context, req RunRequest) (RunResult, error) {
	if strings.TrimSpace(req.ContainerName) == "" {
		return RunResult{}, errors.New("container name is required")
	}
	if strings.TrimSpace(req.Image) == "" {
		return RunResult{}, errors.New("image is required")
	}
	if req.Port <= 0 {
		req.Port = 8080
	}

	envSlice := make([]string, 0, len(req.Env))
	for k, v := range req.Env {
		if strings.TrimSpace(k) == "" {
			continue
		}
		envSlice = append(envSlice, fmt.Sprintf("%s=%s", k, v))
	}

	cfg := &container.Config{
		Image: req.Image,
		Env:   envSlice,
	}

	hostCfg := &container.HostConfig{
		Resources: container.Resources{
			Memory:   256 * 1024 * 1024,
			NanoCPUs: 500_000_000,
		},
	}

	netCfg := &network.NetworkingConfig{
		EndpointsConfig: map[string]*network.EndpointSettings{
			d.networkName: {},
		},
	}

	created, err := d.cli.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:           cfg,
		HostConfig:       hostCfg,
		NetworkingConfig: netCfg,
		Name:             req.ContainerName,
	})
	if err != nil {
		return RunResult{}, fmt.Errorf("create container %q: %w", req.ContainerName, err)
	}

	if _, err := d.cli.ContainerStart(ctx, created.ID, client.ContainerStartOptions{}); err != nil {
		_, _ = d.cli.ContainerRemove(ctx, created.ID, client.ContainerRemoveOptions{Force: true})
		return RunResult{}, fmt.Errorf("start container %q: %w", req.ContainerName, err)
	}

	inspect, err := d.cli.ContainerInspect(ctx, created.ID, client.ContainerInspectOptions{})
	if err != nil {
		return RunResult{}, fmt.Errorf("inspect container %q: %w", created.ID, err)
	}

	var ipAddr string
	if inspect.Container.NetworkSettings != nil && inspect.Container.NetworkSettings.Networks != nil {
		if ep, ok := inspect.Container.NetworkSettings.Networks[d.networkName]; ok {
			ipAddr = ep.IPAddress.String()
		}
	}

	targetURL := fmt.Sprintf("http://%s:%d", req.ContainerName, req.Port)

	return RunResult{
		ContainerID: created.ID,
		ContainerIP: ipAddr,
		TargetURL:   targetURL,
	}, nil
}

func (d *Dispatcher) StopAndRemove(ctx context.Context, containerID string) error {
	if strings.TrimSpace(containerID) == "" {
		return nil
	}

	timeout := 5
	_, err := d.cli.ContainerStop(ctx, containerID, client.ContainerStopOptions{Timeout: &timeout})
	if err != nil {
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "not found") &&
			!strings.Contains(msg, "no such container") &&
			!strings.Contains(msg, "is not running") &&
			!strings.Contains(msg, "container is not running") {
			return fmt.Errorf("stop container %s: %w", containerID, err)
		}
	}

	if _, err := d.cli.ContainerRemove(ctx, containerID, client.ContainerRemoveOptions{Force: true}); err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "not found") || strings.Contains(msg, "no such container") {
			return nil
		}
		return fmt.Errorf("remove container %s: %w", containerID, err)
	}

	return nil
}
