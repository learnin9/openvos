-- 首版接入与路由。金额、冻结、结算和费率随计费流程单独迁移。
CREATE TABLE accounts (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    code VARCHAR(64) NOT NULL UNIQUE,
    name VARCHAR(128) NOT NULL,
    billing_mode ENUM('prepaid', 'postpaid') NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
    CHECK (CHAR_LENGTH(TRIM(code)) > 0 AND CHAR_LENGTH(TRIM(name)) > 0),
    CHECK (billing_mode IN ('prepaid', 'postpaid')),
    CHECK (enabled IN (0, 1))
) ENGINE=InnoDB;

-- 只存归属，不复制 subscriber 的密码或摘要。
CREATE TABLE extensions (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    account_id BIGINT UNSIGNED NOT NULL,
    username VARCHAR(64) NOT NULL,
    domain VARCHAR(64) NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (username, domain),
    UNIQUE (account_id, id),
    FOREIGN KEY (account_id) REFERENCES accounts(id),
    CHECK (CHAR_LENGTH(TRIM(username)) > 0 AND CHAR_LENGTH(TRIM(domain)) > 0),
    CHECK (enabled IN (0, 1))
) ENGINE=InnoDB;

-- 首版固定 IP 中继。来源与送话地址独立，两个方向分别启用。
CREATE TABLE trunks (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    code VARCHAR(32) NOT NULL UNIQUE,
    kind ENUM('customer', 'carrier') NOT NULL,
    account_id BIGINT UNSIGNED NULL,
    source_ip INET6 NOT NULL,
    source_port SMALLINT UNSIGNED NOT NULL,
    source_proto ENUM('udp', 'tcp') NOT NULL,
    gateway_ip INET6 NOT NULL,
    gateway_port SMALLINT UNSIGNED NOT NULL,
    gateway_proto ENUM('udp', 'tcp') NOT NULL,
    allow_receive BOOLEAN NOT NULL DEFAULT FALSE,
    allow_send BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (source_ip, source_port, source_proto),
    UNIQUE (account_id, id),
    FOREIGN KEY (account_id) REFERENCES accounts(id),
    CHECK (CHAR_LENGTH(TRIM(code)) > 0),
    CHECK ((kind = 'customer' AND account_id IS NOT NULL)
        OR (kind = 'carrier' AND account_id IS NULL)),
    CHECK (source_port > 0 AND gateway_port > 0),
    CHECK (source_proto IN ('udp', 'tcp') AND gateway_proto IN ('udp', 'tcp')),
    CHECK (allow_receive IN (0, 1) AND allow_send IN (0, 1))
) ENGINE=InnoDB;

-- 完整 DID 只能落到同一账户下的一个话机或客户中继。
CREATE TABLE inbound_routes (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    source_trunk_id BIGINT UNSIGNED NOT NULL,
    did VARCHAR(64) NOT NULL,
    account_id BIGINT UNSIGNED NOT NULL,
    extension_id BIGINT UNSIGNED NULL,
    target_trunk_id BIGINT UNSIGNED NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (source_trunk_id, did),
    FOREIGN KEY (source_trunk_id) REFERENCES trunks(id),
    FOREIGN KEY (account_id, extension_id) REFERENCES extensions(account_id, id),
    FOREIGN KEY (account_id, target_trunk_id) REFERENCES trunks(account_id, id),
    CHECK (did REGEXP '^[0-9]+$'),
    CHECK ((extension_id IS NULL) <> (target_trunk_id IS NULL)),
    CHECK (source_trunk_id <> target_trunk_id),
    CHECK (enabled IN (0, 1))
) ENGINE=InnoDB;

-- 每个账户独立匹配前缀，保留号码前导零。
CREATE TABLE outbound_routes (
    id BIGINT UNSIGNED AUTO_INCREMENT PRIMARY KEY,
    account_id BIGINT UNSIGNED NOT NULL,
    prefix VARCHAR(64) NOT NULL,
    priority INT UNSIGNED NOT NULL DEFAULT 0,
    target_trunk_id BIGINT UNSIGNED NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    UNIQUE (account_id, prefix, priority),
    FOREIGN KEY (account_id) REFERENCES accounts(id),
    FOREIGN KEY (target_trunk_id) REFERENCES trunks(id),
    CHECK (prefix REGEXP '^[0-9]+$'),
    CHECK (enabled IN (0, 1))
) ENGINE=InnoDB;
