-- emoji avatars were removed: a project that had one goes back to its colored initial
UPDATE projects SET avatar = '' WHERE avatar LIKE 'emoji:%';
