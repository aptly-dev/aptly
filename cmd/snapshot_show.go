package cmd

import (
	"encoding/json"
	"fmt"
	"sort"

	"github.com/aptly-dev/aptly/deb"
	"github.com/smira/commander"
	"github.com/smira/flag"
)

func aptlySnapshotShow(cmd *commander.Command, args []string) error {
	if len(args) != 1 {
		cmd.Usage()
		return commander.ErrCommandError
	}

	jsonFlag := cmd.Flag.Lookup("json").Value.Get().(bool)

	if jsonFlag {
		return aptlySnapshotShowJSON(cmd, args)
	}

	return aptlySnapshotShowTxt(cmd, args)
}

func aptlySnapshotShowTxt(_ *commander.Command, args []string) error {
	var err error
	name := args[0]
	collectionFactory := context.NewCollectionFactory()

	snapshot, err := collectionFactory.SnapshotCollection().ByName(name)
	if err != nil {
		return fmt.Errorf("unable to show: %s", err)
	}

	err = collectionFactory.SnapshotCollection().LoadComplete(snapshot, collectionFactory.RefListCollection())
	if err != nil {
		return fmt.Errorf("unable to show: %s", err)
	}

	fmt.Printf("Name: %s\n", snapshot.Name)
	fmt.Printf("Created At: %s\n", snapshot.CreatedAt.Format("2006-01-02 15:04:05 MST"))
	fmt.Printf("Description: %s\n", snapshot.Description)
	fmt.Printf("Number of packages: %d\n", snapshot.NumPackages())

	size, err := sizeFlag(snapshot.RefList(), collectionFactory)
	if err != nil {
		return err
	}
	printPackagesSize(size)

	if len(snapshot.SourceIDs) > 0 {
		fmt.Printf("Sources:\n")
		for _, sourceID := range snapshot.SourceIDs {
			var name string
			if snapshot.SourceKind == deb.SourceSnapshot {
				var source *deb.Snapshot
				source, err = collectionFactory.SnapshotCollection().ByUUID(sourceID)
				if err != nil {
					continue
				}
				name = source.Name
			} else if snapshot.SourceKind == deb.SourceLocalRepo {
				var source *deb.LocalRepo
				source, err = collectionFactory.LocalRepoCollection().ByUUID(sourceID)
				if err != nil {
					continue
				}
				name = source.Name
			} else if snapshot.SourceKind == deb.SourceRemoteRepo {
				var source *deb.RemoteRepo
				source, err = collectionFactory.RemoteRepoCollection().ByUUID(sourceID)
				if err != nil {
					continue
				}
				name = source.Name
			}

			if name != "" {
				fmt.Printf("  %s [%s]\n", name, snapshot.SourceKind)
			}
		}
	}

	withPackages := context.Flags().Lookup("with-packages").Value.Get().(bool)
	if withPackages {
		_ = ListPackagesRefList(snapshot.RefList(), collectionFactory)
	}

	return err
}

func aptlySnapshotShowJSON(_ *commander.Command, args []string) error {
	collectionFactory := context.NewCollectionFactory()
	var err error

	name := args[0]

	snapshot, err := collectionFactory.SnapshotCollection().ByName(name)
	if err != nil {
		return fmt.Errorf("unable to show: %s", err)
	}

	err = collectionFactory.SnapshotCollection().LoadComplete(snapshot, collectionFactory.RefListCollection())
	if err != nil {
		return fmt.Errorf("unable to show: %s", err)
	}

	// include the sources
	if len(snapshot.SourceIDs) > 0 {
		for _, sourceID := range snapshot.SourceIDs {
			if snapshot.SourceKind == deb.SourceSnapshot {
				var source *deb.Snapshot
				source, err = collectionFactory.SnapshotCollection().ByUUID(sourceID)
				if err != nil {
					continue
				}
				snapshot.Snapshots = append(snapshot.Snapshots, source)
			} else if snapshot.SourceKind == deb.SourceLocalRepo {
				var source *deb.LocalRepo
				source, err = collectionFactory.LocalRepoCollection().ByUUID(sourceID)
				if err != nil {
					continue
				}
				snapshot.LocalRepos = append(snapshot.LocalRepos, source)
			} else if snapshot.SourceKind == deb.SourceRemoteRepo {
				var source *deb.RemoteRepo
				source, err = context.NewCollectionFactory().RemoteRepoCollection().ByUUID(sourceID)
				if err != nil {
					continue
				}
				snapshot.RemoteRepos = append(snapshot.RemoteRepos, source)
			}
		}
	}

	size, err := sizeFlag(snapshot.RefList(), collectionFactory)
	if err != nil {
		return err
	}

	// include packages if requested
	withPackages := context.Flags().Lookup("with-packages").Value.Get().(bool)
	if withPackages {
		var list *deb.PackageList
		list, err = deb.NewPackageListFromRefList(snapshot.RefList(), collectionFactory.PackageCollection(), context.Progress())
		if err != nil {
			return fmt.Errorf("unable to get package list: %s", err)
		}

		list.PrepareIndex()
		_ = list.ForEachIndexed(func(p *deb.Package) error {
			snapshot.Packages = append(snapshot.Packages, p.GetFullName())
			return nil
		})

		sort.Strings(snapshot.Packages)
	}

	var output []byte
	if output, err = json.MarshalIndent(struct {
		*deb.Snapshot
		Size *deb.PackagesSize `json:",omitempty"`
	}{snapshot, size}, "", "  "); err == nil {
		fmt.Println(string(output))
	}

	return err
}

func makeCmdSnapshotShow() *commander.Command {
	cmd := &commander.Command{
		Run:       aptlySnapshotShow,
		UsageLine: "show <name>",
		Short:     "shows details about snapshot",
		Long: `
Command show displays full information about a snapshot.

Example:

    $ aptly snapshot show wheezy-main
`,
		Flag: *flag.NewFlagSet("aptly-snapshot-show", flag.ExitOnError),
	}

	cmd.Flag.Bool("json", false, "display record in JSON format")
	cmd.Flag.Bool("with-packages", false, "show list of packages")
	cmd.Flag.Bool("size", false, "show total size of the package files")

	return cmd
}
