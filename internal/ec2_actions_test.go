package internal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	stdsync "sync"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ec2"
	"github.com/bporter816/aws-tui/internal/repo"
	"github.com/gdamore/tcell/v2"
)

// fakeEC2 is a local EC2 endpoint serving instances, volumes and key pairs from the
// given XML and recording the other requests it gets. It never reaches AWS.
type fakeEC2 struct {
	instances, volumes, keyPairs string
	mu                           stdsync.Mutex
	calls                        []url.Values
}

func (f *fakeEC2) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	params, _ := url.ParseQuery(string(body))
	w.Header().Set("Content-Type", "text/xml")
	switch action := params.Get("Action"); action {
	case "DescribeInstances":
		io.WriteString(w, `<DescribeInstancesResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><reservationSet><item><instancesSet>`+f.instances+`</instancesSet></item></reservationSet></DescribeInstancesResponse>`)
	case "DescribeVolumes":
		io.WriteString(w, `<DescribeVolumesResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><volumeSet>`+f.volumes+`</volumeSet></DescribeVolumesResponse>`)
	case "DescribeKeyPairs":
		io.WriteString(w, `<DescribeKeyPairsResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><keySet>`+f.keyPairs+`</keySet></DescribeKeyPairsResponse>`)
	case "CreateKeyPair":
		f.mu.Lock()
		f.calls = append(f.calls, params)
		f.mu.Unlock()
		io.WriteString(w, `<CreateKeyPairResponse xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><keyName>`+params.Get("KeyName")+`</keyName><keyPairId>key-new</keyPairId><keyMaterial>`+testPrivateKey+`</keyMaterial></CreateKeyPairResponse>`)
	default:
		f.mu.Lock()
		f.calls = append(f.calls, params)
		f.mu.Unlock()
		io.WriteString(w, `<`+action+`Response xmlns="http://ec2.amazonaws.com/doc/2016-11-15/"><requestId>1</requestId></`+action+`Response>`)
	}
}

func (f *fakeEC2) getCalls() []url.Values {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]url.Values(nil), f.calls...)
}

const (
	testInstanceXML = `<item><instanceId>i-1</instanceId><instanceState><name>running</name></instanceState>` +
		`<placement><availabilityZone>us-east-1a</availabilityZone></placement>` +
		`<blockDeviceMapping><item><deviceName>/dev/xvda</deviceName><ebs><volumeId>vol-root</volumeId><deleteOnTermination>true</deleteOnTermination></ebs></item></blockDeviceMapping>` +
		`<tagSet><item><key>Name</key><value>web-1</value></item></tagSet></item>`
	otherZoneInstanceXML = `<item><instanceId>i-2</instanceId><instanceState><name>running</name></instanceState>` +
		`<placement><availabilityZone>us-east-1b</availabilityZone></placement></item>`
	availableVolumeXML = `<item><volumeId>vol-1</volumeId><status>available</status><availabilityZone>us-east-1a</availabilityZone></item>`
	attachedVolumeXML  = `<item><volumeId>vol-1</volumeId><status>in-use</status><availabilityZone>us-east-1a</availabilityZone>` +
		`<attachmentSet><item><instanceId>i-1</instanceId><status>attached</status><device>/dev/sdf</device></item></attachmentSet></item>`
)

func newFakeEC2Repo(t *testing.T, allowWrite bool, fake *fakeEC2) *repo.EC2 {
	t.Helper()
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	client := ec2.New(ec2.Options{
		Region:           "us-east-1",
		BaseEndpoint:     aws.String(srv.URL),
		Credentials:      aws.AnonymousCredentials{},
		RetryMaxAttempts: 1,
	})
	return repo.NewEC2(client, allowWrite)
}

func actionNames(actions []KeyAction) []string {
	var names []string
	for _, a := range actions {
		names = append(names, a.Description)
	}
	return names
}

func TestEC2ReadOnlyHasNoWriteActions(t *testing.T) {
	r := newFakeEC2Repo(t, false, &fakeEC2{})
	if got := actionNames(NewEC2Instances(r, &Application{}).GetKeyActions()); len(got) != 1 {
		t.Errorf("expected only Tags for instances in read-only mode, got %v", got)
	}
	if got := actionNames(NewEBSVolumes(r, &Application{}).GetKeyActions()); len(got) != 1 {
		t.Errorf("expected only Tags for volumes in read-only mode, got %v", got)
	}
}

func frontPage(a *Application) string {
	name, _ := a.pages.GetFrontPage()
	return name
}

func TestEC2InstanceTerminate(t *testing.T) {
	fake := &fakeEC2{instances: testInstanceXML}
	r := newFakeEC2Repo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewEC2Instances(r, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	typeKeys(t, a, screen, "D")
	if name := frontPage(a); name != "confirm" {
		t.Fatalf("expected confirmation, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyEnter) // Cancel is the default button
	if got := fake.getCalls(); len(got) != 0 {
		t.Fatalf("expected no calls after cancel, got %v", got)
	}

	typeKeys(t, a, screen, "D", tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	if len(got) != 1 || got[0].Get("Action") != "TerminateInstances" || got[0].Get("InstanceId.1") != "i-1" {
		t.Fatalf("expected TerminateInstances of i-1, got %v", got)
	}
	if name := frontPage(a); name == "confirm" {
		t.Errorf("expected confirmation to be closed")
	}
}

func TestTerminateTextListsDeletedVolumes(t *testing.T) {
	fake := &fakeEC2{instances: testInstanceXML}
	r := newFakeEC2Repo(t, true, fake)
	instances, err := r.ListInstances(t.Context())
	if err != nil || len(instances) != 1 {
		t.Fatalf("expected one instance, got %v, %v", instances, err)
	}
	text := terminateText(instances[0])
	for _, s := range []string{"web-1 (i-1)", "cannot be undone", "/dev/xvda vol-root: DELETED"} {
		if !strings.Contains(text, s) {
			t.Errorf("expected %q in %q", s, text)
		}
	}
}

func TestEC2InstanceForceStop(t *testing.T) {
	fake := &fakeEC2{instances: testInstanceXML}
	r := newFakeEC2Repo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewEC2Instances(r, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	// Cancel > Stop > Force stop
	typeKeys(t, a, screen, "x", tcell.KeyTab, tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	if len(got) != 1 || got[0].Get("Action") != "StopInstances" || got[0].Get("Force") != "true" {
		t.Fatalf("expected forced StopInstances, got %v", got)
	}
}

func TestEBSVolumeDetachAndDelete(t *testing.T) {
	fake := &fakeEC2{volumes: attachedVolumeXML}
	r := newFakeEC2Repo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewEBSVolumes(r, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	typeKeys(t, a, screen, "d", tcell.KeyTab, tcell.KeyEnter)
	typeKeys(t, a, screen, "D", tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	if len(got) != 2 {
		t.Fatalf("expected two calls, got %v", got)
	}
	if got[0].Get("Action") != "DetachVolume" || got[0].Get("InstanceId") != "i-1" || got[0].Get("Force") != "false" {
		t.Errorf("expected DetachVolume from i-1, got %v", got[0])
	}
	if got[1].Get("Action") != "DeleteVolume" || got[1].Get("VolumeId") != "vol-1" {
		t.Errorf("expected DeleteVolume of vol-1, got %v", got[1])
	}
}

func TestEBSVolumeAttach(t *testing.T) {
	fake := &fakeEC2{instances: otherZoneInstanceXML + testInstanceXML, volumes: availableVolumeXML}
	r := newFakeEC2Repo(t, true, fake)
	a, screen := newTestApplication(t, nil)
	v := NewEBSVolumes(r, a)
	a.app.QueueUpdate(func() { addComponent(t, a, v) })
	sync(t, a)

	// Instance (only i-1 is in the volume's zone) > Device > Attach, then confirm
	typeKeys(t, a, screen, "a")
	if name := frontPage(a); name != "form" {
		t.Fatalf("expected attach form, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyTab, tcell.KeyBackspace2, "g", tcell.KeyTab, tcell.KeyEnter)
	if name := frontPage(a); name != "confirm" {
		t.Fatalf("expected confirmation, got page %q", name)
	}
	typeKeys(t, a, screen, tcell.KeyTab, tcell.KeyEnter)
	got := fake.getCalls()
	if len(got) != 1 || got[0].Get("Action") != "AttachVolume" || got[0].Get("InstanceId") != "i-1" || got[0].Get("Device") != "/dev/sdg" {
		t.Fatalf("expected AttachVolume of vol-1 to i-1 as /dev/sdg, got %v", got)
	}
	if name := frontPage(a); name == "form" || name == "confirm" {
		t.Errorf("expected form to be closed, got page %q", name)
	}
}
