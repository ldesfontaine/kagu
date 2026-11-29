-- Un annuaire d'avant la 061 (sans les machines, que chaque banc inscrit) :
-- export_v1_migration.yaml est son export, pris sur v1.0.0 (8305f3a3).
--   ghost  blog                      pas 2 : son principal
--   wiki   docs                      pas 2 : son principal
--   proxy  blog, docs, outils  déployé  pas 5 : socle (fournit proxy)
--   cron   docs, outils              pas 5 : choix en attente, non rangé
--   solo   aucun               déployé  pas 3 : le projet « solo »
-- blog est publié sans composant saisi : il perd proxy, ses composants se
-- figent (pas 6).
INSERT INTO projects (id, name, title, slug, created_at, updated_at) VALUES
	('prj_00000000000000a1', 'blog', 'Blog', 'blog', 1, 1),
	('prj_00000000000000a2', 'docs', '', NULL, 1, 1),
	('prj_00000000000000a3', 'outils', '', NULL, 1, 1);
INSERT INTO declared_services (id, machine_id, name, title, nature, origin, declared_by, created_at, updated_at) VALUES
	('svc_00000000000000b1', '11111111-2222-4333-8444-555555555555', 'ghost', 'Le blog', 'application', 'container', 'operator', 1, 1),
	('svc_00000000000000b2', '11111111-2222-4333-8444-555555555555', 'wiki', '', 'application', 'container', 'operator', 1, 1),
	('svc_00000000000000b3', '11111111-2222-4333-8444-555555555555', 'proxy', '', 'infra', 'container', 'operator', 1, 1),
	('svc_00000000000000b4', '11111111-2222-4333-8444-555555555555', 'cron', '', 'application', 'container', 'operator', 1, 1),
	('svc_00000000000000b5', '11111111-2222-4333-8444-555555555555', 'solo', '', 'application', 'container', 'operator', 1, 1);
INSERT INTO service_units (id, service_id, name, kind, image, version, digest, container_name, systemd_unit, ports, data_path, update_policy, position) VALUES
	('unit_00000000000000a1', 'svc_00000000000000b1', 'ghost', 'container', 'docker.io/library/ghost', '5.96', '', 'ghost', '', '[]', '', 'watch', 0),
	('unit_00000000000000a2', 'svc_00000000000000b2', 'wiki', 'container', 'docker.io/library/nginx', '1.27', '', 'wiki', '', '[]', '', 'watch', 0),
	('unit_00000000000000a3', 'svc_00000000000000b3', 'proxy', 'container', 'docker.io/library/traefik', '3.1.2', '', 'traefik', '', '[]', '', 'ignore', 0),
	('unit_00000000000000a4', 'svc_00000000000000b4', 'cron', 'container', 'docker.io/library/busybox', '1.37', '', 'cron', '', '[]', '', 'watch', 0),
	('unit_00000000000000a5', 'svc_00000000000000b5', 'solo', 'container', 'docker.io/library/nginx', '1.27', '', 'solo', '', '[]', '', 'watch', 0);
INSERT INTO service_provides (service_id, capability) VALUES ('svc_00000000000000b3', 'proxy');
INSERT INTO project_services (project_id, service_id) VALUES
	('prj_00000000000000a1', 'svc_00000000000000b1'),
	('prj_00000000000000a2', 'svc_00000000000000b2'),
	('prj_00000000000000a1', 'svc_00000000000000b3'), ('prj_00000000000000a2', 'svc_00000000000000b3'), ('prj_00000000000000a3', 'svc_00000000000000b3'),
	('prj_00000000000000a2', 'svc_00000000000000b4'), ('prj_00000000000000a3', 'svc_00000000000000b4');
INSERT INTO action_runs (id, action, machine_name, service_id, state, refusal_reason, not_after, seq, requested_by, requested_at) VALUES
	('a0a0a0a0a0a0d001', 'docker.deploy', 'app-1', 'svc_00000000000000b3', 'succeeded', '', 9, 1, 'operator', 5),
	('a0a0a0a0a0a0d002', 'docker.deploy', 'app-1', 'svc_00000000000000b5', 'succeeded', '', 9, 2, 'operator', 5);
