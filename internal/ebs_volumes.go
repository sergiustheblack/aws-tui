package internal

import (
	"context"
	"strconv"

	"github.com/bporter816/aws-tui/internal/model"
	"github.com/bporter816/aws-tui/internal/repo"
	"github.com/bporter816/aws-tui/internal/utils"
	"github.com/gdamore/tcell/v2"
)

func NewEBSVolumes(repo *repo.EC2, app *Application) *TableView[model.EC2Volume] {
	return NewTableView(
		"EC2",
		[]string{"Volumes"},
		[]string{"NAME", "ID", "STATE", "TYPE", "SIZE", "IOPS", "THROUGHPUT", "ATTACHMENTS", "ENCRYPTED"},
		func(ctx context.Context) ([]model.EC2Volume, error) {
			return repo.ListVolumes(ctx, nil)
		},
		func(v model.EC2Volume) []string {
			var name, size, iops, throughput, attachments, encrypted string
			if n, ok := utils.LookupEC2Tag(v.Tags, "Name"); ok {
				name = n
			}
			if v.Size != nil {
				size = strconv.Itoa(int(*v.Size)) + " GiB"
			}
			if v.Iops != nil {
				iops = strconv.Itoa(int(*v.Iops))
			}
			if v.Throughput != nil {
				throughput = strconv.Itoa(int(*v.Throughput))
			}
			attachments = strconv.Itoa(len(v.Attachments))
			if v.Encrypted != nil {
				encrypted = utils.BoolToString(*v.Encrypted, "Yes", "No")
			}
			return []string{
				name,
				utils.DerefString(v.VolumeId, ""),
				utils.TitleCase(string(v.State)),
				string(v.VolumeType),
				size,
				iops,
				throughput,
				attachments,
				encrypted,
			}
		},
		func(v *TableView[model.EC2Volume]) []KeyAction {
			actions := []KeyAction{
				{
					Key:         tcell.NewEventKey(tcell.KeyRune, 'T', tcell.ModNone),
					Description: "Tags",
					Action: func() {
						id, err := v.GetColSelection("ID")
						if err != nil {
							return
						}
						app.AddAndSwitch(NewTags(repo, v.GetService(), id, app))
					},
				},
			}
			if !repo.AllowWrite() {
				return actions
			}
			return append(actions,
				KeyAction{
					Key:         tcell.NewEventKey(tcell.KeyRune, 'a', tcell.ModNone),
					Description: "Attach",
					Action:      onSelected(app, v, repo, app.showAttachVolumeForm),
				},
				KeyAction{
					Key:         tcell.NewEventKey(tcell.KeyRune, 'd', tcell.ModNone),
					Description: "Detach",
					Action:      onSelected(app, v, repo, app.detachVolume),
				},
				KeyAction{
					Key:         tcell.NewEventKey(tcell.KeyRune, 'D', tcell.ModNone),
					Description: "Delete",
					Action:      onSelected(app, v, repo, app.deleteVolume),
				},
			)
		},
	)
}

func init() {
	register("EC2.Volumes", func(r Repos, app *Application) Component {
		return NewEBSVolumes(r.EC2, app)
	})
}
