package fleet

// Registry deployment operations. Every write that succeeds notifies fleet
// listeners via changed(), so the dashboard refreshes; reads do not.

// withChange runs a deployment write and, on success only, announces the
// fleet change. It is the shape every Registry deployment setter shares.
func (r *Registry) withChange(write func() error) error {
	if err := write(); err != nil {
		return err
	}
	r.changed()
	return nil
}

// CreateDeployment records a new SSH deployment.
func (r *Registry) CreateDeployment(deployment *Deployment) error {
	return r.deployments.Create(deployment)
}

// ReplaceDeployment stores a deployment, replacing any existing record for the
// same host and SSH port.
func (r *Registry) ReplaceDeployment(deployment *Deployment) error {
	return r.withChange(func() error { return r.deployments.ReplaceByHostPort(deployment) })
}

// GetDeployment returns a deployment by ID.
func (r *Registry) GetDeployment(id string) (*Deployment, error) {
	return r.deployments.Get(id)
}

// ListDeployments returns all deployments, newest first.
func (r *Registry) ListDeployments() ([]Deployment, error) {
	return r.deployments.List()
}

// FailedDeployments returns only the deployments whose install failed.
func (r *Registry) FailedDeployments() ([]Deployment, error) {
	return r.deployments.ListByStatus(DeployFailed)
}

// SetDeploymentStatus updates a deployment's status and optional error.
func (r *Registry) SetDeploymentStatus(id, status, errMsg string) error {
	return r.withChange(func() error { return r.deployments.SetStatus(id, status, errMsg) })
}

// SetDeploymentConnectDiag records the structured evidence collected when an
// installed agent never connected.
func (r *Registry) SetDeploymentConnectDiag(id, diag string) error {
	return r.withChange(func() error { return r.deployments.SetConnectDiag(id, diag) })
}

// SetDeploymentRunning marks a deployment as running with its remote PID.
func (r *Registry) SetDeploymentRunning(id, pid string) error {
	return r.withChange(func() error { return r.deployments.SetRunning(id, pid) })
}

// SetDeploymentStopped marks a deployment as stopped.
func (r *Registry) SetDeploymentStopped(id string) error {
	return r.withChange(func() error { return r.deployments.SetStopped(id) })
}

// DeleteDeploymentsForDevice removes every deployment linked to a device, so
// an orphan row cannot reinstall the agent after the device was forgotten.
func (r *Registry) DeleteDeploymentsForDevice(deviceID string) error {
	return r.withChange(func() error { return r.deployments.DeleteForDevice(deviceID) })
}
