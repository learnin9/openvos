-- 两个进程均通过本机 TCP 连接。建表和版本管理只交给部署管理员。
GRANT SELECT ON opensips.version TO 'opensips'@'127.0.0.1';
GRANT SELECT ON opensips.subscriber TO 'opensips'@'127.0.0.1';
GRANT SELECT ON opensips.address TO 'opensips'@'127.0.0.1';
GRANT SELECT ON opensips.dr_groups TO 'opensips'@'127.0.0.1';
GRANT SELECT ON opensips.dr_rules TO 'opensips'@'127.0.0.1';
GRANT SELECT, UPDATE (state) ON opensips.dr_gateways TO 'opensips'@'127.0.0.1';
GRANT SELECT, UPDATE (state) ON opensips.dr_carriers TO 'opensips'@'127.0.0.1';
GRANT SELECT, INSERT, UPDATE, DELETE ON opensips.location TO 'opensips'@'127.0.0.1';
GRANT SELECT, INSERT, UPDATE, DELETE ON opensips.dialog TO 'opensips'@'127.0.0.1';
GRANT INSERT ON opensips.acc TO 'opensips'@'127.0.0.1';
GRANT INSERT ON opensips.missed_calls TO 'opensips'@'127.0.0.1';

-- 管理端发布配置，查询注册和话单。不能回读认证摘要或修改运行中的注册位置。
GRANT SELECT ON opensips.version TO 'openvos'@'127.0.0.1';
GRANT SELECT (id, username, domain), INSERT, UPDATE, DELETE ON opensips.subscriber TO 'openvos'@'127.0.0.1';
GRANT SELECT, INSERT, UPDATE, DELETE ON opensips.address TO 'openvos'@'127.0.0.1';
GRANT SELECT, INSERT, UPDATE, DELETE ON opensips.dr_rules TO 'openvos'@'127.0.0.1';
GRANT SELECT, INSERT, UPDATE, DELETE ON opensips.dr_gateways TO 'openvos'@'127.0.0.1';
GRANT SELECT ON opensips.location TO 'openvos'@'127.0.0.1';
GRANT SELECT ON opensips.acc TO 'openvos'@'127.0.0.1';
GRANT SELECT ON opensips.missed_calls TO 'openvos'@'127.0.0.1';
