-- Run with psql -XAt -v ON_ERROR_STOP=1. The output contains secrets.
SELECT json_build_object('version', 1, 'repositories', coalesce(json_agg(
  json_build_object(
    'name', r.name, 'url', r.url, 'password', r.repository_password,
    'enabled', r.enabled, 'scanMinutes', r.scan_interval_minutes,
    'checkMinutes', r.check_interval_minutes, 'comment', r.comment,
    'daily', r.keep_daily, 'weekly', r.keep_weekly, 'monthly', r.keep_monthly,
    'yearly', r.keep_yearly, 'last', r.keep_last, 'group', g.name,
    'env', (SELECT json_object_agg(property_key,property_value)
            FROM repository_properties WHERE repository_id=r.id),
    'snapshots', (SELECT json_agg(json_build_object(
        'id', snapshot_id, 'tree', tree_hash, 'hostname', hostname, 'username', username,
        'paths', ARRAY[paths], 'tags', ARRAY[tags], 'time', snapshot_time::timestamptz,
        'start', backup_start::timestamptz, 'duration', duration_millis,
        'bytes', total_size, 'files', total_file_count) ORDER BY snapshot_time DESC)
        FROM snapshots WHERE repository_id=r.id AND snapshot_time IS NOT NULL),
    'history', (SELECT json_agg(json_build_object('time', scanned_at::timestamptz,
        'raw', total_size, 'unique', uncompressed_size, 'logical', logical_size) ORDER BY scanned_at DESC)
        FROM (SELECT * FROM scan_results WHERE repository_id=r.id AND status='SUCCESS'
              AND total_size IS NOT NULL ORDER BY scanned_at DESC LIMIT 360) h),
    'scan', (SELECT status FROM scan_results WHERE repository_id=r.id ORDER BY scanned_at DESC LIMIT 1),
    'check', (SELECT status FROM check_results WHERE repository_id=r.id ORDER BY checked_at DESC LIMIT 1),
    'checked', r.last_checked::timestamptz
  ) ORDER BY r.id), '[]'::json))
FROM restic_repositories r LEFT JOIN repository_groups g ON g.id=r.group_id;
