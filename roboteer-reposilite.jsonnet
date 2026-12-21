// Example config file for Reposilite (--reposilite-url).
//
// Must be a function taking the JWT claims, returning a list of permissions.
// Null entries are dropped, so "if ... then ..." works without an "else".
// Returning an empty list rejects the token.
//
// Each permission is a route of the Reposilite access token:
//   path:        must start with '/', e.g. '/releases/com/acme/'. See https://reposilite.com/guide/routes
//   permissions: list of 'r' (read) and 'w' (write).

// Helpers to build the permission objects.
local lib = {
  read(path):: { path: path, permissions: ['r'] },
  write(path):: { path: path, permissions: ['r', 'w'] },
};

function(claims)
  local owner = std.get(claims, 'repository_owner');
  local repository = std.get(claims, 'repository', '');
  local environment = std.get(claims, 'environment');

  // Maven group path for the repository, e.g. acme/deploy-tools => /com/acme/deploy-tools/
  local groupPath = '/com/%s/' % std.asciiLower(repository);

  if owner == 'acme' then [
    lib.read('/private/com/acme/'),
    if environment == 'maven' then lib.write('/releases' + groupPath),
    if environment == 'maven' then lib.write('/snapshots' + groupPath),
  ]
