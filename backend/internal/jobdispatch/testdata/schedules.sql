INSERT INTO jobdispatch_servers VALUES
  (0,0,'{"is_reachable":true,"is_usable":true,"delete_unused_volumes":true}'),
  (1,1,'{"is_reachable":true,"is_usable":true,"stripe_invoice_paid":true,"docker_cleanup_frequency":"daily"}'),
  (2,2,'{"is_reachable":true,"is_usable":true}'),
  (3,1,'{"stripe_invoice_paid":true,"force_disabled":true,"docker_cleanup_frequency":"monthly"}');
INSERT INTO jobdispatch_schedules (kind,id,team_id,server_id,frequency,enabled,resource_status) VALUES
  ('backups',1,1,1,'hourly',true,''),
  ('backups',2,1,3,'hourly',true,''),
  ('backups',3,1,1,'hourly',false,''),
  ('backups',4,1,1,'not a cron',true,''),
  ('tasks',10,1,1,'hourly',true,'running:healthy'),
  ('tasks',20,1,1,'hourly',true,'exited'),
  ('tasks',30,2,2,'hourly',true,'running'),
  ('volume-backups',10,1,1,'@hourly',true,''),
  ('volume-backups',11,0,0,'@hourly',true,'');
INSERT INTO jobdispatch_volume_executions(id,backup_id,stop_pending,needs_attention)
  VALUES (104,10,true,true);
