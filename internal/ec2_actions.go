package internal

import (
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	ec2Types "github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/bporter816/aws-tui/internal/model"
	"github.com/bporter816/aws-tui/internal/repo"
	"github.com/bporter816/aws-tui/internal/utils"
	"github.com/rivo/tview"
)

// describeInstance names an instance for confirmation dialogs: "name (id)".
func describeInstance(v model.EC2Instance) string {
	id := aws.ToString(v.InstanceId)
	if name, ok := utils.LookupEC2Tag(v.Tags, "Name"); ok && name != "" {
		return fmt.Sprintf("%v (%v)", name, id)
	}
	return id
}

// describeVolume names a volume for confirmation dialogs: "name (id)".
func describeVolume(v model.EC2Volume) string {
	id := aws.ToString(v.VolumeId)
	if name, ok := utils.LookupEC2Tag(v.Tags, "Name"); ok && name != "" {
		return fmt.Sprintf("%v (%v)", name, id)
	}
	return id
}

// terminateText warns what terminating the instance does, including which of
// its EBS volumes get deleted with it.
func terminateText(v model.EC2Instance) string {
	lines := []string{
		"Terminate instance " + describeInstance(v) + "?",
		"This cannot be undone.",
	}
	for _, m := range v.BlockDeviceMappings {
		if m.Ebs == nil {
			continue
		}
		fate := "kept"
		if aws.ToBool(m.Ebs.DeleteOnTermination) {
			fate = "DELETED"
		}
		lines = append(lines, fmt.Sprintf("%v %v: %v", aws.ToString(m.DeviceName), aws.ToString(m.Ebs.VolumeId), fate))
	}
	return strings.Join(lines, "\n")
}

func (a *Application) startInstance(r *repo.EC2, v model.EC2Instance, done func()) {
	id := aws.ToString(v.InstanceId)
	a.confirm("Start instance "+tview.Escape(describeInstance(v))+"?", []confirmAction{{
		Label: "Start",
		Run:   func() error { return r.StartInstance(a.ctx, id) },
	}}, done)
}

func (a *Application) stopInstance(r *repo.EC2, v model.EC2Instance, done func()) {
	id := aws.ToString(v.InstanceId)
	actions := []confirmAction{
		{Label: "Stop", Run: func() error { return r.StopInstance(a.ctx, id, false, false) }},
		{Label: "Force stop", Run: func() error { return r.StopInstance(a.ctx, id, true, false) }},
	}
	if v.HibernationOptions != nil && aws.ToBool(v.HibernationOptions.Configured) {
		actions = append(actions, confirmAction{Label: "Hibernate", Run: func() error { return r.StopInstance(a.ctx, id, false, true) }})
	}
	a.confirm("Stop instance "+tview.Escape(describeInstance(v))+"?\nForce stop skips the OS shutdown.", actions, done)
}

func (a *Application) rebootInstance(r *repo.EC2, v model.EC2Instance, done func()) {
	id := aws.ToString(v.InstanceId)
	a.confirm("Reboot instance "+tview.Escape(describeInstance(v))+"?", []confirmAction{{
		Label: "Reboot",
		Run:   func() error { return r.RebootInstance(a.ctx, id) },
	}}, done)
}

func (a *Application) terminateInstance(r *repo.EC2, v model.EC2Instance, done func()) {
	id := aws.ToString(v.InstanceId)
	a.confirm(tview.Escape(terminateText(v)), []confirmAction{{
		Label: "Terminate",
		Run:   func() error { return r.TerminateInstance(a.ctx, id) },
	}}, done)
}

// detachVolume asks how to detach the volume. A volume attached to several
// instances (Multi-Attach) gets a button per instance.
func (a *Application) detachVolume(r *repo.EC2, v model.EC2Volume, done func()) {
	id := aws.ToString(v.VolumeId)
	var attached []string
	for _, att := range v.Attachments {
		if att.State != ec2Types.VolumeAttachmentStateDetached {
			attached = append(attached, aws.ToString(att.InstanceId))
		}
	}
	text := "Detach volume " + tview.Escape(describeVolume(v))
	switch len(attached) {
	case 0:
		a.ShowError(errors.New("volume " + id + " is not attached"))
		return
	case 1:
		instanceId := attached[0]
		a.confirm(text+" from "+instanceId+"?\nUnmount it first; force detach can corrupt data.", []confirmAction{
			{Label: "Detach", Run: func() error { return r.DetachVolume(a.ctx, id, instanceId, false) }},
			{Label: "Force detach", Run: func() error { return r.DetachVolume(a.ctx, id, instanceId, true) }},
		}, done)
	default:
		var actions []confirmAction
		for _, instanceId := range attached {
			actions = append(actions, confirmAction{
				Label: instanceId,
				Run:   func() error { return r.DetachVolume(a.ctx, id, instanceId, false) },
			})
		}
		a.confirm(text+" from which instance?\nUnmount it first.", actions, done)
	}
}

func (a *Application) deleteVolume(r *repo.EC2, v model.EC2Volume, done func()) {
	id := aws.ToString(v.VolumeId)
	a.confirm("Delete volume "+tview.Escape(describeVolume(v))+"?\nThis cannot be undone; snapshots are kept.", []confirmAction{{
		Label: "Delete",
		Run:   func() error { return r.DeleteVolume(a.ctx, id) },
	}}, done)
}

// attachableInstances returns the instances v can be attached to: those in
// its availability zone that are not being terminated.
func attachableInstances(instances []model.EC2Instance, v model.EC2Volume) []model.EC2Instance {
	var res []model.EC2Instance
	for _, i := range instances {
		if i.Placement == nil || aws.ToString(i.Placement.AvailabilityZone) != aws.ToString(v.AvailabilityZone) {
			continue
		}
		if i.State != nil && (i.State.Name == ec2Types.InstanceStateNameShuttingDown || i.State.Name == ec2Types.InstanceStateNameTerminated) {
			continue
		}
		res = append(res, i)
	}
	return res
}

// showAttachVolumeForm lets the user pick an instance and device name to
// attach the volume to.
func (a *Application) showAttachVolumeForm(r *repo.EC2, v model.EC2Volume, done func()) {
	all, err := r.ListInstances(a.ctx)
	if err != nil {
		a.ShowError(err)
		return
	}
	instances := attachableInstances(all, v)
	if len(instances) == 0 {
		a.ShowError(errors.New("no instances in " + aws.ToString(v.AvailabilityZone) + " to attach the volume to"))
		return
	}
	var options []string
	for _, i := range instances {
		options = append(options, describeInstance(i))
	}

	closeForm := func() {
		a.pages.RemovePage("form")
		a.app.SetFocus(a.pages)
	}
	form := tview.NewForm()
	form.SetBorder(true).SetTitle(" Attach " + describeVolume(v) + " ")
	form.SetButtonStyle(buttonStyle).SetButtonActivatedStyle(buttonActivatedStyle)
	form.AddDropDown("Instance", options, 0, nil)
	form.AddInputField("Device", "/dev/sdf", 30, nil, nil)
	form.AddButton("Attach", func() {
		index, _ := form.GetFormItemByLabel("Instance").(*tview.DropDown).GetCurrentOption()
		device := strings.TrimSpace(form.GetFormItemByLabel("Device").(*tview.InputField).GetText())
		if index < 0 || device == "" {
			a.ShowError(errors.New("pick an instance and a device name"))
			return
		}
		instance := instances[index]
		volumeId, instanceId := aws.ToString(v.VolumeId), aws.ToString(instance.InstanceId)
		text := fmt.Sprintf("Attach volume %v to %v as %v?", describeVolume(v), describeInstance(instance), device)
		a.confirm(tview.Escape(text), []confirmAction{{
			Label: "Attach",
			Run:   func() error { return r.AttachVolume(a.ctx, volumeId, instanceId, device) },
		}}, func() {
			closeForm()
			done()
		})
	})
	form.AddButton("Cancel", closeForm)

	centered := tview.NewGrid().
		SetColumns(0, 70, 0).
		SetRows(0, 9, 0).
		AddItem(form, 1, 1, 1, 1, 0, 0, true)
	a.pages.AddPage("form", centered, true, true)
	a.app.SetFocus(form)
}

// onSelected returns a key action that calls f with the item selected in v and
// a callback that refreshes v, for f to call once it has changed the item.
func onSelected[T, R any](app *Application, v *TableView[T], r R, f func(R, T, func())) func() {
	return func() {
		item, err := v.Selected()
		if err != nil {
			return
		}
		f(r, item, func() {
			if err := v.Render(app.ctx); err != nil {
				app.ShowError(err)
			}
		})
	}
}
