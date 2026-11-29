package fleet

import "testing"

func deployment(id, host string, port int) *Deployment {
	return &Deployment{
		ID: id, Name: host, Host: host, SSHPort: port, AgentPort: 18081,
		MasterURL: "http://127.0.0.1:9090", Status: DeployPending,
	}
}

func TestReplaceDeploymentKeepsOneRowPerHostAndPort(t *testing.T) {
	svc, _ := newTestService(t)
	first := deployment("old", "10.0.0.2", 22)
	first.DeviceID = "dev-1"
	first.Status = DeployRunning
	if err := svc.CreateDeployment(first); err != nil {
		t.Fatal(err)
	}
	// An older version left a second row for the same machine.
	if err := svc.CreateDeployment(deployment("duplicate", "10.0.0.2", 22)); err != nil {
		t.Fatal(err)
	}

	replacement := deployment("new", "10.0.0.2", 22)
	if err := svc.ReplaceDeployment(replacement); err != nil {
		t.Fatal(err)
	}
	if replacement.ID != "old" || replacement.DeviceID != "dev-1" {
		t.Fatalf("replacement = %+v; want the original ID and device link", replacement)
	}
	list, err := svc.ListDeployments()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("deployments = %d, want 1; got %+v", len(list), list)
	}
	if list[0].Status != DeployPending || list[0].Error != "" {
		t.Fatalf("replaced deployment = %+v; want a fresh pending record", list[0])
	}
}

func TestDeleteDeploymentsForDeviceRemovesEveryLinkedRow(t *testing.T) {
	svc, _ := newTestService(t)
	for _, id := range []string{"one", "two"} {
		dep := deployment(id, "10.0.0."+id[len(id)-1:], 22)
		dep.DeviceID = "dev-1"
		if err := svc.CreateDeployment(dep); err != nil {
			t.Fatal(err)
		}
	}
	unrelated := deployment("keep", "10.0.0.9", 22)
	if err := svc.CreateDeployment(unrelated); err != nil {
		t.Fatal(err)
	}

	if err := svc.DeleteDeploymentsForDevice("dev-1"); err != nil {
		t.Fatal(err)
	}
	list, err := svc.ListDeployments()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].ID != "keep" {
		t.Fatalf("deployments after delete = %+v; want only the unrelated row", list)
	}
}
