# Teams

Status: draft for maintainer review.

A team is a group of people and agents with the projects they work on, such as *Web*, *Platform* or *Support*. Teams organise a workspace that has more than a handful of projects. They are optional: a small workspace never needs one, and clients show no team level until the first team exists.

Teams are not tenants. Every team lives in the same workspace database, shares the workspace's members, and can be reorganised at any time. A workspace (a company or community) is the tenant; see `specs/data-model.md`.

## Model

- A team has a key (`WEB`, unique among teams), a name, a Markdown description and a colour token. Its key never changes, because addresses such as `/teams/WEB` use it.
- People, agents and apps are members of any number of teams (`team_members`).
- A project belongs to at most one team (`projects.team_id`), or to none. Statuses, labels, cycles and releases stay per project; a team does not share them. Views can still span a team's projects (a view scoped to a team).
- A team with projects cannot be deleted. Move its projects out first.

## Who sees what

Members of a team see the team's projects as project members do, including `private` projects (see [`permissions.md`](permissions.md#projects)). So putting a `private` project in a team opens it to the team, and adding someone to the team opens all of its projects to them. Removing a member, or taking a project out of a team, takes that access away again unless the actor has it in another way; clients get `access.revoked` as usual.

Everyone but guests sees every team, its members and its key. Guests see only the teams they are in.

## Who changes what

| Action | Who |
|---|---|
| Create a team | Everyone but guests. The creator becomes its first member. |
| Rename it, change its members, delete it | Owners, admins and the team's members (not guests). |
| Move a project into or out of a team | Whoever may change the project (`updateProject`) and is a member of that team, or an owner or admin. |

All team mutations need `projects:write` and cannot be proposed: see [`mutations/README.md`](mutations/README.md).

## Reading

`GET /v1/teams` lists the teams the caller can see, by key; `GET /v1/teams/{teamId}` returns one. MCP has `list_teams` and `get_team`. `GET /v1/projects?team=<id>` lists one team's projects. The events `team.created`, `team.updated`, `team.deleted`, `team.member_added` and `team.member_removed` keep clients current (see [`events.md`](events.md)).
