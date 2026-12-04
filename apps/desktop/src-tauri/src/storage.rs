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
        if version > 2 {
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
                "SELECT id, server, name, label, port, project_id, has_token
             FROM tunnels WHERE (?1 IS NULL OR server=?1) ORDER BY label COLLATE NOCASE, id",
            )
            .map_err(storage)?;
        query
            .query_map([server], read_tunnel)
            .map_err(storage)?
            .collect::<rusqlite::Result<_>>()
            .map_err(storage)
    }

    pub fn tunnel(&self, id: i64) -> Result<(Tunnel, bool)> {
        self.0.query_row(
            "SELECT id, server, name, label, port, project_id, has_token FROM tunnels WHERE id=?1",
            [id], read_tunnel,
        ).optional().map_err(storage)?.ok_or("missingTunnel")
    }

    pub fn save_tunnel(&self, server: &str, input: TunnelInput) -> Result<i64> {
        let input = input.validate()?;
        match input.id {
            Some(id) => {
                let (old, _) = self.tunnel(id)?;
                if old.server != server || old.name != input.name {
                    return Err("immutableTunnel");
                }
                self.0
                    .execute(
                        "UPDATE tunnels SET label=?1, port=?2, project_id=?3 WHERE id=?4",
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
                    "INSERT INTO tunnels (server, name, label, port, project_id, has_token)
                     VALUES (?1, ?2, ?3, ?4, ?5, EXISTS(SELECT 1 FROM credentials WHERE server=?1 AND name=?2))",
                    params![server, input.name, input.label, input.port, input.project_id],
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
            .prepare("SELECT id, name FROM projects ORDER BY name COLLATE NOCASE, id")
            .map_err(storage)?;
        let mut projects = query
            .query_map([], |row| {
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
        let duplicate = self
            .0
            .query_row(
                "SELECT EXISTS(SELECT 1 FROM projects WHERE name=?1 AND (?2 IS NULL OR id<>?2))",
                params![name, id],
                |row| row.get::<_, bool>(0),
            )
            .map_err(storage)?;
        if duplicate {
            return Err("duplicateProject");
        }
        if let Some(id) = id {
            if self
                .0
                .execute("UPDATE projects SET name=?1 WHERE id=?2", params![name, id])
                .map_err(storage)?
                == 0
            {
                return Err("invalidProject");
            }
            Ok(id)
        } else {
            let count: u32 = self
                .0
                .query_row("SELECT count(*) FROM projects", [], |row| row.get(0))
                .map_err(storage)?;
            if count >= 64 {
                return Err("configurationLimit");
            }
            self.0
                .execute("INSERT INTO projects (name) VALUES (?1)", [name])
                .map_err(storage)?;
            Ok(self.0.last_insert_rowid())
        }
    }

    pub fn membership(&self, id: i64, port: u16, add: bool) -> Result<()> {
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
            .execute("DELETE FROM projects WHERE id=?1", [id])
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
        db.clear().unwrap();
        assert!(db.tunnels(None).unwrap().is_empty());
    }
}
