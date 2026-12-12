use crate::model::{Project, Result, Settings, Tunnel, TunnelInput, valid_title};
use rusqlite::{Connection, OptionalExtension, params};
use std::path::Path;

pub struct Store(Connection);

impl Store {
    pub fn open(path: &Path) -> Result<Self> {
        Self::initialize(Connection::open(path).map_err(storage)?)
    }

    fn initialize(mut connection: Connection) -> Result<Self> {
        connection
            .execute_batch(
                "PRAGMA foreign_keys=ON; PRAGMA journal_mode=WAL; PRAGMA secure_delete=ON;",
            )
            .map_err(storage)?;
        let version: i64 = connection
            .query_row("PRAGMA user_version", [], |row| row.get(0))
            .map_err(storage)?;
        if version > 5 {
            return Err("storageVersion");
        }
        if version == 0 {
            let tx = connection.transaction().map_err(storage)?;
            tx.execute_batch(
                "CREATE TABLE settings (id INTEGER PRIMARY KEY CHECK(id=1), value TEXT NOT NULL);
                 CREATE TABLE projects (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE);
                 CREATE TABLE members (
                    project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
                    port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
                    PRIMARY KEY(project_id, port)
                 );
                 CREATE TABLE tunnels (
                    id INTEGER PRIMARY KEY,
                    server TEXT NOT NULL,
                    name TEXT NOT NULL,
                    label TEXT NOT NULL,
                    port INTEGER NOT NULL CHECK(port BETWEEN 1 AND 65535),
                    project_id INTEGER REFERENCES projects(id) ON DELETE SET NULL,
                    has_token INTEGER NOT NULL DEFAULT 0,
                    UNIQUE(server, name)
                 );
                 PRAGMA user_version=1;",
            )
            .map_err(storage)?;
            tx.commit().map_err(storage)?;
        }
        if version < 2 {
            let tx = connection.transaction().map_err(storage)?;
            tx.execute_batch(
                "CREATE TABLE credentials (server TEXT NOT NULL, name TEXT NOT NULL, PRIMARY KEY(server, name));
                 INSERT INTO credentials SELECT server, name FROM tunnels WHERE has_token=1;
                 PRAGMA user_version=2;",
            ).map_err(storage)?;
            tx.commit().map_err(storage)?;
        }
        if version < 3 {
            let tx = connection.transaction().map_err(storage)?;
            tx.execute_batch(
                "ALTER TABLE tunnels ADD COLUMN published INTEGER NOT NULL DEFAULT 0;
                 PRAGMA user_version=3;",
            )
            .map_err(storage)?;
            tx.commit().map_err(storage)?;
        }
        if version < 4 {
            let tx = connection.transaction().map_err(storage)?;
            tx.execute_batch(
                "ALTER TABLE tunnels ADD COLUMN owner TEXT NOT NULL DEFAULT '';
                 PRAGMA user_version=4;",
            )
            .map_err(storage)?;
            tx.commit().map_err(storage)?;
        }
        if version < 5 {
            // Keep the existing IDs and references while changing the name constraint.
            connection
                .execute_batch("PRAGMA foreign_keys=OFF;")
                .map_err(storage)?;
            let migrated = (|| {
                let tx = connection.transaction().map_err(storage)?;
                tx.execute_batch(
                    "CREATE TABLE projects_scoped (
                       id INTEGER PRIMARY KEY,
                       name TEXT NOT NULL,
                       owner TEXT NOT NULL DEFAULT '',
                       UNIQUE(owner,name)
                     );
                     INSERT INTO projects_scoped(id,name) SELECT id,name FROM projects;
                     DROP TABLE projects;
                     ALTER TABLE projects_scoped RENAME TO projects;
                     PRAGMA user_version=5;",
                )
                .map_err(storage)?;
                tx.commit().map_err(storage)
            })();
            connection
                .execute_batch("PRAGMA foreign_keys=ON;")
                .map_err(storage)?;
            migrated?;
        }
        Ok(Self(connection))
    }

    pub fn settings(&self) -> Result<Settings> {
        let encoded: Option<String> = self
            .0
            .query_row("SELECT value FROM settings WHERE id=1", [], |row| {
                row.get(0)
            })
            .optional()
            .map_err(storage)?;
        match encoded {
            Some(data) => serde_json::from_str(&data).map_err(|_| "storage"),
            None => Ok(Settings::default()),
        }
    }

    pub fn save_settings(&self, settings: &Settings) -> Result<()> {
        let value = serde_json::to_string(settings).map_err(|_| "storage")?;
        self.0.execute("INSERT INTO settings (id, value) VALUES (1, ?1) ON CONFLICT(id) DO UPDATE SET value=excluded.value", [value]).map_err(storage)?;
        Ok(())
    }

    pub fn tunnels(&self, server: Option<&str>) -> Result<Vec<(Tunnel, bool)>> {
        let mut query = self
            .0
            .prepare(
                "SELECT id, server, name, label, port, project_id, has_token, published
             FROM tunnels WHERE (?1 IS NULL OR server=?1) AND owner=?2 ORDER BY label COLLATE NOCASE, id",
            )
            .map_err(storage)?;
        query
            .query_map(params![server, self.owner()?], read_tunnel)
            .map_err(storage)?
            .collect::<rusqlite::Result<_>>()
            .map_err(storage)
    }

    pub fn tunnel(&self, id: i64) -> Result<(Tunnel, bool)> {
        self.0.query_row(
            "SELECT id, server, name, label, port, project_id, has_token, published FROM tunnels WHERE id=?1 AND owner=?2",
            params![id,self.owner()?], read_tunnel,
        ).optional().map_err(storage)?.ok_or("missingTunnel")
    }

    fn owner(&self) -> Result<String> {
        Ok(self
            .settings()?
            .account
            .map(|account| account.owner_key().to_owned())
            .unwrap_or_default())
    }

    fn workspace_owner(&self) -> Result<String> {
        let settings = self.settings()?;
        Ok(settings.account.map_or_else(String::new, |account| {
            format!("{}|{}", settings.gateway.server, account.owner_key())
        }))
    }

    fn check_project(&self, id: i64) -> Result<()> {
        let owned = self
            .0
            .query_row(
                "SELECT EXISTS(SELECT 1 FROM projects WHERE id=?1 AND owner=?2)",
                params![id, self.workspace_owner()?],
                |row| row.get::<_, bool>(0),
            )
            .map_err(storage)?;
        if owned { Ok(()) } else { Err("invalidProject") }
    }

    pub fn adopt_account_tunnels(
        &mut self,
        server: &str,
        owner: &str,
        names: &[String],
    ) -> Result<()> {
        let tx = self.0.transaction().map_err(storage)?;
        for name in names {
            tx.execute(
                "UPDATE tunnels SET owner=?1, project_id=NULL WHERE server=?2 AND name=?3 AND owner=''",
                params![owner, server, name],
            )
            .map_err(storage)?;
        }
        tx.commit().map_err(storage)
    }

    pub fn mark_published(&self, id: i64) -> Result<()> {
        self.0
            .execute("UPDATE tunnels SET published=1 WHERE id=?1", [id])
            .map_err(storage)?;
        Ok(())
    }

    pub fn save_tunnel(&self, server: &str, input: TunnelInput) -> Result<i64> {
        let input = input.validate()?;
        if let Some(id) = input.project_id {
            self.check_project(id)?;
        }
        match input.id {
            Some(id) => {
                let (old, _) = self.tunnel(id)?;
                if old.server != server || old.name != input.name {
                    return Err("immutableTunnel");
                }
                self.0
                    .execute(
                        "UPDATE tunnels SET label=?1, port=?2, project_id=?3,
                         published=CASE WHEN port=?2 THEN published ELSE 0 END WHERE id=?4",
                        params![input.label, input.port, input.project_id, id],
                    )
                    .map_err(storage)?;
                Ok(id)
            }
            None => {
                let count: u32 = self
                    .0
                    .query_row("SELECT count(*) FROM tunnels", [], |row| row.get(0))
                    .map_err(storage)?;
                if count >= 128 {
                    return Err("configurationLimit");
                }
                let exists = self
                    .0
                    .query_row(
                        "SELECT EXISTS(SELECT 1 FROM tunnels WHERE server=?1 AND name=?2)",
                        params![server, input.name],
                        |row| row.get::<_, bool>(0),
                    )
                    .map_err(storage)?;
                if exists {
                    return Err("duplicateTunnel");
                }
                self.0.execute(
                    "INSERT INTO tunnels (server, name, label, port, project_id, has_token, owner)
                     VALUES (?1, ?2, ?3, ?4, ?5, EXISTS(SELECT 1 FROM credentials WHERE server=?1 AND name=?2), ?6)",
                    params![server, input.name, input.label, input.port, input.project_id, self.owner()?],
                ).map_err(storage)?;
                Ok(self.0.last_insert_rowid())
            }
        }
    }

    pub fn save_credential(&mut self, server: &str, name: &str) -> Result<()> {
        let known = self
            .0
            .query_row(
                "SELECT EXISTS(SELECT 1 FROM credentials WHERE server=?1 AND name=?2)",
                params![server, name],
                |row| row.get::<_, bool>(0),
            )
            .map_err(storage)?;
        if !known {
            let count: u32 = self
                .0
                .query_row("SELECT count(*) FROM credentials", [], |row| row.get(0))
                .map_err(storage)?;
            if count >= 128 {
                return Err("configurationLimit");
            }
        }
        let tx = self.0.transaction().map_err(storage)?;
        tx.execute(
            "INSERT OR IGNORE INTO credentials (server, name) VALUES (?1, ?2)",
            params![server, name],
        )
        .map_err(storage)?;
        tx.execute(
            "UPDATE tunnels SET has_token=1 WHERE server=?1 AND name=?2",
            params![server, name],
        )
        .map_err(storage)?;
        tx.commit().map_err(storage)
    }

    pub fn forget_credential(&mut self, server: &str, name: &str) -> Result<()> {
        let tx = self.0.transaction().map_err(storage)?;
        tx.execute(
            "UPDATE tunnels SET has_token=0 WHERE server=?1 AND name=?2",
            params![server, name],
        )
        .map_err(storage)?;
        tx.execute(
            "DELETE FROM credentials WHERE server=?1 AND name=?2",
            params![server, name],
        )
        .map_err(storage)?;
        tx.commit().map_err(storage)
    }

    pub fn credentials(&self) -> Result<Vec<(String, String)>> {
        let mut query = self
            .0
            .prepare("SELECT server, name FROM credentials")
            .map_err(storage)?;
        query
            .query_map([], |row| Ok((row.get(0)?, row.get(1)?)))
            .map_err(storage)?
            .collect::<rusqlite::Result<_>>()
            .map_err(storage)
    }

    pub fn delete_tunnel(&mut self, id: i64) -> Result<()> {
        let (tunnel, _) = self.tunnel(id)?;
        let tx = self.0.transaction().map_err(storage)?;
        tx.execute(
            "DELETE FROM credentials WHERE server=?1 AND name=?2",
            params![tunnel.server, tunnel.name],
        )
        .map_err(storage)?;
        tx.execute("DELETE FROM tunnels WHERE id=?1", [id])
            .map_err(storage)?;
        tx.commit().map_err(storage)
    }

    pub fn projects(&self) -> Result<Vec<Project>> {
        let mut query = self
            .0
            .prepare(
                "SELECT id, name FROM projects WHERE owner=?1 ORDER BY name COLLATE NOCASE, id",
            )
            .map_err(storage)?;
        let mut projects = query
            .query_map([self.workspace_owner()?], |row| {
                Ok(Project {
                    id: row.get(0)?,
                    name: row.get(1)?,
                    ports: Vec::new(),
                })
            })
            .map_err(storage)?
            .collect::<rusqlite::Result<Vec<_>>>()
            .map_err(storage)?;
        let mut membership = self
            .0
            .prepare("SELECT port FROM members WHERE project_id=?1 ORDER BY port")
            .map_err(storage)?;
        for project in &mut projects {
            project.ports = membership
                .query_map([project.id], |row| row.get::<_, u16>(0))
                .map_err(storage)?
                .collect::<rusqlite::Result<_>>()
                .map_err(storage)?;
        }
        Ok(projects)
    }

    pub fn save_project(&self, id: Option<i64>, name: &str) -> Result<i64> {
        let name = name.trim();
        if !valid_title(name) {
            return Err("invalidProject");
        }
        let owner = self.workspace_owner()?;
        let duplicate = self
            .0
            .query_row(
                "SELECT EXISTS(SELECT 1 FROM projects WHERE name=?1 AND (?2 IS NULL OR id<>?2) AND owner=?3)",
                params![name, id, owner],
                |row| row.get::<_, bool>(0),
            )
            .map_err(storage)?;
        if duplicate {
            return Err("duplicateProject");
        }
        if let Some(id) = id {
            if self
                .0
                .execute(
                    "UPDATE projects SET name=?1 WHERE id=?2 AND owner=?3",
                    params![name, id, owner],
                )
                .map_err(storage)?
                == 0
            {
                return Err("invalidProject");
            }
            Ok(id)
        } else {
            let count: u32 = self
                .0
                .query_row(
                    "SELECT count(*) FROM projects WHERE owner=?1",
                    [&owner],
                    |row| row.get(0),
                )
                .map_err(storage)?;
            if count >= 64 {
                return Err("configurationLimit");
            }
            self.0
                .execute(
                    "INSERT INTO projects (name,owner) VALUES (?1,?2)",
                    params![name, owner],
                )
                .map_err(storage)?;
            Ok(self.0.last_insert_rowid())
        }
    }

    pub fn membership(&self, id: i64, port: u16, add: bool) -> Result<()> {
        self.check_project(id)?;
        if port == 0 {
            return Err("invalidTunnel");
        }
        if add {
            let count: u32 = self
                .0
                .query_row(
                    "SELECT count(*) FROM members WHERE project_id=?1",
                    [id],
                    |row| row.get(0),
                )
                .map_err(storage)?;
            if count >= 128 {
                return Err("configurationLimit");
            }
            self.0
                .execute(
                    "INSERT OR IGNORE INTO members (project_id, port) VALUES (?1, ?2)",
                    params![id, port],
                )
                .map_err(storage)?;
        } else {
            self.0
                .execute(
                    "DELETE FROM members WHERE project_id=?1 AND port=?2",
                    params![id, port],
                )
                .map_err(storage)?;
        }
        Ok(())
    }

    pub fn delete_project(&self, id: i64) -> Result<()> {
        self.0
            .execute(
                "DELETE FROM projects WHERE id=?1 AND owner=?2",
                params![id, self.workspace_owner()?],
            )
            .map_err(storage)?;
        Ok(())
    }

    pub fn clear(&mut self) -> Result<()> {
        let tx = self.0.transaction().map_err(storage)?;
        tx.execute_batch("DELETE FROM credentials; DELETE FROM tunnels; DELETE FROM projects; DELETE FROM settings;")
            .map_err(storage)?;
        tx.commit().map_err(storage)?;
        self.0
            .execute_batch("PRAGMA wal_checkpoint(TRUNCATE);")
            .map_err(storage)
    }
}

fn read_tunnel(row: &rusqlite::Row<'_>) -> rusqlite::Result<(Tunnel, bool)> {
    Ok((
        Tunnel {
            id: row.get(0)?,
            server: row.get(1)?,
            name: row.get(2)?,
            label: row.get(3)?,
            port: row.get(4)?,
            project_id: row.get(5)?,
            published: row.get(7)?,
        },
        row.get(6)?,
    ))
}

fn storage(_: rusqlite::Error) -> &'static str {
    "storage"
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn cloud_account_workspace_isolation() {
        let db = Store::initialize(Connection::open_in_memory().unwrap()).unwrap();
        let mut settings = Settings::default();
        settings.gateway.server = "https://gateway.relay.test".into();
        settings.account = Some(crate::model::Account {
            username: "Alice".into(),
            email: "alice@example.com".into(),
            role: "user".into(),
            max_live: Some(1),
        });
        db.save_settings(&settings).unwrap();
        let project = db.save_project(None, "Portfolio").unwrap();
        let tunnel = db
            .save_tunnel(
                &settings.gateway.server,
                TunnelInput {
                    id: None,
                    name: "alice-site".into(),
                    label: "Alice".into(),
                    port: 3000,
                    project_id: Some(project),
                },
            )
            .unwrap();
        settings.account.as_mut().unwrap().email = "bob@example.com".into();
        db.save_settings(&settings).unwrap();
        assert!(
            db.tunnels(Some(&settings.gateway.server))
                .unwrap()
                .is_empty()
        );
        assert_eq!(db.tunnel(tunnel).err(), Some("missingTunnel"));
        assert!(db.projects().unwrap().is_empty());
        assert_eq!(db.membership(project, 3000, true), Err("invalidProject"));
        db.save_project(None, "Portfolio").unwrap();
        settings.account.as_mut().unwrap().email = "alice@example.com".into();
        db.save_settings(&settings).unwrap();
        assert_eq!(db.tunnel(tunnel).unwrap().0.id, tunnel);
        assert_eq!(db.projects().unwrap()[0].id, project);
    }

    #[test]
    fn migrations_relationships_and_gateway_isolation() {
        let mut db = Store::initialize(Connection::open_in_memory().unwrap()).unwrap();
        let project_id = db.save_project(None, "Portfolio").unwrap();
        db.membership(project_id, 3000, true).unwrap();
        let input = || TunnelInput {
            id: None,
            name: "preview".into(),
            label: "Preview".into(),
            port: 3000,
            project_id: Some(project_id),
        };
        let id = db.save_tunnel("https://one.relay.test", input()).unwrap();
        assert_eq!(
            db.save_tunnel("https://one.relay.test", input()),
            Err("duplicateTunnel")
        );
        db.save_tunnel("https://two.relay.test", input()).unwrap();
        db.save_credential("https://one.relay.test", "preview")
            .unwrap();
        assert_eq!(db.tunnels(Some("https://one.relay.test")).unwrap().len(), 1);
        assert!(db.tunnel(id).unwrap().1);
        assert_eq!(db.projects().unwrap()[0].ports, [3000]);
        db.delete_project(project_id).unwrap();
        assert_eq!(db.tunnel(id).unwrap().0.project_id, None);
        assert!(!db.tunnel(id).unwrap().0.published);
        db.mark_published(id).unwrap();
        assert!(db.tunnel(id).unwrap().0.published);
        let mut edited = input();
        edited.id = Some(id);
        edited.project_id = None;
        db.save_tunnel("https://one.relay.test", edited).unwrap();
        assert!(db.tunnel(id).unwrap().0.published);
        let mut relocated = input();
        relocated.id = Some(id);
        relocated.project_id = None;
        relocated.port = 4000;
        db.save_tunnel("https://one.relay.test", relocated).unwrap();
        assert!(!db.tunnel(id).unwrap().0.published);
        db.clear().unwrap();
        assert!(db.tunnels(None).unwrap().is_empty());
    }
}
