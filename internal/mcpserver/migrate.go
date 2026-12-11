package mcpserver

// The default profile's one-time migration (D6 of the default-profile issue, aw4
// i_1m8qd8bnp4rj3a7acxwx5v). Until the default profile had a field of
// its own, it resolved the global on switch as the legacy profile does: unset is
// on for a scripted server (Scopes.GlobalOn). It now reads unset as off,
// so a server that was on at global only because it was scripted would go
// off. The migration writes an explicit global on for each such server, once:
// $DUN_HOME/mcp.json records that it ran (ConfigFile.Migrated), and a
// server scripted after that is not turned on by it.
//
// Only the global layer is read (base and mcp.json): a project's or a
// session's mode decided a global switch for that workspace alone, which a
// global write would carry to every workspace.

// migration is ConfigFile.Migrated once MigrateGlobalOn ran.
const migration = 1

// MigrateGlobalOn runs the migration if it has not run: it returns the
// servers it turned on at global and the file written ("" when it had run).
func MigrateGlobalOn(base []Server) (on []string, path string, err error) {
	path = UserServersFile()
	f, err := ReadConfig(path)
	if err != nil {
		return nil, "", err
	}
	if f != nil && f.Migrated >= migration {
		return nil, "", nil
	}
	cat, err := loadCatalog("", base)
	if err != nil {
		return nil, "", err
	}
	defVia, err := LoadDefaultVia()
	if err != nil {
		defVia = ViaDirect // a bad value placed nothing in the shell
	}
	for _, e := range cat {
		if e.global.Autostart != nil || IsBuiltin(e.def.ID) || e.def.Disabled || (e.def.Command == "" && e.def.URL == "") {
			continue
		}
		via, err := NormalizeVia(e.global.Via)
		if err != nil {
			continue // Resolve refuses it; nothing was on
		}
		if e.global.Via == "" && defVia == ViaScripted && !agentInstance(e.global.Instance, "", "") {
			via = ViaScripted
		}
		if via == ViaScripted {
			on = append(on, e.def.ID)
		}
	}
	if f == nil {
		f = &ConfigFile{}
	}
	yes := true
	for _, id := range on {
		i := -1
		for j := range f.Servers {
			if f.Servers[j].ID == id {
				i = j
			}
		}
		if i < 0 {
			f.Servers = append(f.Servers, Spec{ID: id})
			i = len(f.Servers) - 1
		}
		f.Servers[i].Autostart = &yes
	}
	f.Migrated = migration
	return on, path, writeUserServers(path, f)
}
