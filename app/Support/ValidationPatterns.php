<?php

namespace App\Support;

use App\Enums\BuildPackTypes;
use Illuminate\Validation\ValidationException;

/**
 * Shared validation patterns for consistent use across the application
 */
class ValidationPatterns
{
    /**
     * Pattern for names excluding all dangerous characters
     */
    public const NAME_PATTERN = '/^[\p{L}\p{M}\p{N}\s\-_.@\/&()#,:+]+$/uD';

    /**
     * Pattern for removing characters not allowed in names (the opposite of NAME_PATTERN).
     */
    public const INVALID_NAME_CHARACTERS_PATTERN = '/[^\p{L}\p{M}\p{N}\s\-_.@\/&()#,:+]/u';

    /**
     * Pattern for descriptions excluding all dangerous characters with some additional allowed characters
     */
    public const DESCRIPTION_PATTERN = '/^[\p{L}\p{M}\p{N}\s\-_.,!?()\'\"+=*@\/&]+$/uD';

    /**
     * Pattern for file paths (dockerfile location, docker compose location, etc.)
     * Allows alphanumeric, dots, hyphens, underscores, slashes, @, ~, and +
     */
    public const FILE_PATH_PATTERN = '/^\/[a-zA-Z0-9._\-\/~@+]+$/D';

    /**
     * Pattern for directory paths (base_directory, publish_directory, etc.)
     * Like FILE_PATH_PATTERN but also allows bare "/" (root directory)
     */
    public const DIRECTORY_PATH_PATTERN = '/^\/([a-zA-Z0-9._\-\/~@+]*)?$/D';

    /**
     * Pattern for Docker build target names (multi-stage build stage names)
     * Allows alphanumeric, dots, hyphens, and underscores
     */
    public const DOCKER_TARGET_PATTERN = '/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/D';

    /**
     * Pattern for SSH usernames.
     * Allows alphanumeric characters, dots, hyphens, and underscores. The first character must not be
     * a hyphen, so ssh and scp cannot read the user as an option.
     * The terminal server uses the same rule (docker/coolify-terminal/terminal-utils.js).
     */
    public const SERVER_USERNAME_PATTERN = '/^[a-zA-Z0-9_.][a-zA-Z0-9._-]*$/D';

    /**
     * Pattern for removing characters not allowed in SSH usernames.
     */
    public const INVALID_SERVER_USERNAME_CHARACTERS_PATTERN = '/[^A-Za-z0-9.\-_]/';

    /**
     * Token-aware pattern for shell-safe command strings (docker compose commands, docker run options).
     *
     * Accepts a sequence of the following tokens only:
     *   [ \t]+          — whitespace (space / tab)
     *   &&              — logical AND (matched before bare & can match anything)
     *   ||              — logical OR  (matched before bare | can match anything)
     *   "[^"$`\\\n\r]*" — balanced double-quoted string; blocks $, backtick, \, newlines inside
     *   '[^'\n\r]*'     — balanced single-quoted string; blocks newlines inside (all else literal)
     *   [safe-chars]+   — unquoted alphanumerics + safe path/arg chars (includes glob *, ?, and !)
     *
     * Blocked everywhere (outside and inside unquoted tokens):
     *   bare & (background op), bare |, ;, $, `, (, ), <, >, \, newline, CR
     *
     * Blocked inside double-quoted spans specifically:
     *   $ (variable/command expansion), ` (command substitution), \ (escape)
     *
     * Legitimate use cases preserved:
     *   docker compose build && docker tag x && docker push y
     *   make build || make clean
     *   rm *.tmp      cp src/?.js dist/
     *   ! grep -q foo && echo missing
     *   docker compose up -d --build-arg VERSION="1.0.0"
     *   --entrypoint "sh -c 'npm start'"
     */
    public const SHELL_SAFE_COMMAND_PATTERN = '/^(?:[ \t]+|&&|\|\||"[^"$`\\\\\n\r]*"|\'[^\'\n\r]*\'|[a-zA-Z0-9._\-\/=:@,+\[\]{}#%^~*?!]+)+$/D';

    /**
     * Pattern for Docker volume names
     * Must start with alphanumeric, followed by alphanumeric, dots, hyphens, or underscores
     * Matches Docker's volume naming rules
     */
    public const VOLUME_NAME_PATTERN = '/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/D';

    /**
     * Pattern for Docker container names
     * Must start with alphanumeric, followed by alphanumeric, dots, hyphens, or underscores
     */
    public const CONTAINER_NAME_PATTERN = '/\A[a-zA-Z0-9][a-zA-Z0-9._-]*\z/';

    /**
     * Pattern for Docker network names
     * Must start with alphanumeric, followed by alphanumeric, dots, hyphens, or underscores
     * Matches Docker's network naming rules and prevents shell injection
     */
    public const DOCKER_NETWORK_PATTERN = '/^[a-zA-Z0-9][a-zA-Z0-9._-]*$/D';

    /**
     * Pattern for S3 bucket names.
     *
     * Bucket names must be 3-63 characters, start and end with a letter or
     * digit, and contain only letters, digits, dots, and hyphens. Uppercase
     * letters remain supported for legacy and S3-compatible buckets.
     */
    public const S3_BUCKET_NAME_PATTERN = '/\A(?=.{3,63}\z)[A-Za-z0-9][A-Za-z0-9.-]*[A-Za-z0-9]\z/';

    /**
     * Pattern for Docker-compatible environment variable keys.
     * Environment variable keys are later interpolated into shell commands as Docker build args, so only shell-safe identifier characters are allowed.
     */
    public const ENVIRONMENT_VARIABLE_KEY_PATTERN = '/\A[A-Za-z_][A-Za-z0-9_.]*\z/u';

    /**
     * Pattern for environment variable keys written to shell-sourced files.
     */
    public const SHELL_ENVIRONMENT_VARIABLE_KEY_PATTERN = '/\A[A-Za-z_][A-Za-z0-9_]*\z/u';

    /**
     * Characters that are valid in some URL positions but unsafe for values
     * that are later reused in shell assignment contexts, and the braces of a
     * shared variable reference, which the Compose parsers would resolve.
     */
    public const APPLICATION_DOMAIN_FORBIDDEN_PATTERN = '/[`$;&|<>()\\\\\r\n]|\{\{|\}\}/';

    /**
     * Pattern for SQL-safe unquoted database identifiers (usernames, database names).
     * Allows letters, digits, underscore; first char must be letter or underscore.
     * Excludes all shell metacharacters. Max 63 chars (Postgres identifier limit).
     */
    public const DB_IDENTIFIER_PATTERN = '/^[A-Za-z_][A-Za-z0-9_]{0,62}$/D';

    /**
     * Pattern for a PostgreSQL database that a backup is restored into. Applications choose these
     * names, so dots, dashes and a leading digit are allowed. "=" and "://" are not, because the
     * PostgreSQL clients read such a name as a connection string. The template databases are
     * excluded: their contents are copied into every new database.
     */
    public const POSTGRES_RESTORE_DATABASE_PATTERN = '/\A(?!template[01]\z)[A-Za-z0-9_][A-Za-z0-9_.-]{0,62}\z/';

    /**
     * Pattern for database passwords.
     * Excludes shell-dangerous characters: backtick, $, ;, |, &, <, >, \, ', ", space, newline, CR, tab, null.
     * Allows a broad set of printable characters so passwords remain strong.
     */
    public const DB_PASSWORD_PATTERN = '/^[A-Za-z0-9!@#%^*()_+\-=\[\]{}:,.?\/~]+$/D';

    /**
     * Pattern for Docker image repository names without a tag.
     *
     * Allows an optional registry host/port followed by lowercase repository
     * path components. A bracketed IPv6 registry host ([2a01:4f8::1]:5000) may
     * only hold hex digits, ':' and '.'. A trailing @sha256 marker is accepted for existing
     * digest-based dockerimage records that store the digest hash separately.
     */
    public const DOCKER_IMAGE_NAME_PATTERN = '/\A(?=.{1,255}\z)(?:(?:(?:[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?|\[[0-9a-f:.]+\])(?::[0-9]+)?\/)?[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*(?:\/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*)(?:@sha256)?\z/';

    /**
     * Pattern for literal Docker image tags.
     *
     * Docker tags may contain letters, digits, underscores, dots, and hyphens,
     * must start with an alphanumeric/underscore, and are limited to 128 chars.
     */
    public const DOCKER_IMAGE_LITERAL_TAG_PATTERN = '/\A[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}\z/';

    /**
     * Pattern for Docker image tags of applications.
     *
     * Same as DOCKER_IMAGE_LITERAL_TAG_PATTERN, but
     * $VAR, ${VAR}, ${VAR:-default} and ${VAR-default} references are also allowed,
     * because Docker Compose fills them in from the application's environment
     * variables at deploy time. A default may only hold tag characters. Other
     * expansions ($(...), ${VAR:?...}, nested references, $1, $$) are rejected.
     */
    public const DOCKER_IMAGE_TAG_PATTERN = '/\A(?=.{1,128}\z)(?:[A-Za-z0-9_]|\$(?:[A-Za-z_][A-Za-z0-9_]*+|\{[A-Za-z_][A-Za-z0-9_]*+(?::?-[A-Za-z0-9_.-]*+)?\}))(?:[A-Za-z0-9_.-]|\$(?:[A-Za-z_][A-Za-z0-9_]*+|\{[A-Za-z_][A-Za-z0-9_]*+(?::?-[A-Za-z0-9_.-]*+)?\}))*\z/';

    /**
     * Normalize environment variable keys before validation and storage.
     */
    public static function normalizeEnvironmentVariableKey(string $value): string
    {
        return str($value)->trim()->value;
    }

    /**
     * Get validation rules for environment variable keys.
     */
    public static function environmentVariableKeyRules(bool $required = true, int $maxLength = 255): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "max:$maxLength";
        $rules[] = 'regex:'.self::ENVIRONMENT_VARIABLE_KEY_PATTERN;

        return $rules;
    }

    /**
     * Get validation messages for environment variable key fields.
     */
    public static function environmentVariableKeyMessages(string $field = 'key', string $label = 'key'): array
    {
        return [
            "{$field}.regex" => "The {$label} must start with a letter or underscore and may only contain letters, numbers, underscores, and dots.",
            "{$field}.max" => "The {$label} may not be greater than :max characters.",
        ];
    }

    /**
     * Check if a string is a valid environment variable key.
     */
    public static function isValidEnvironmentVariableKey(string $value): bool
    {
        return preg_match(self::ENVIRONMENT_VARIABLE_KEY_PATTERN, $value) === 1;
    }

    /**
     * Make an environment variable key safe to show in deployment logs.
     *
     * Control characters are escaped and long values are truncated so an
     * unexpected key cannot corrupt or overflow the deployment log output.
     */
    public static function displayShellEnvironmentVariableKey(string $value, int $maxLength = 80): string
    {
        $printable = str($value)
            ->replace(["\0", "\r", "\n", "\t"], ['\\0', '\\r', '\\n', '\\t'])
            ->value();

        $printable = preg_replace_callback(
            '/[\x00-\x1F\x7F]/',
            fn (array $matches): string => sprintf('\\x%02X', ord($matches[0])),
            $printable,
        );

        if ($printable === '') {
            return '(empty)';
        }

        return str($printable)->limit($maxLength)->value();
    }

    /**
     * Validate an environment variable key before writing it to a shell-sourced file.
     */
    public static function validatedShellEnvironmentVariableKey(string $value): string
    {
        if (preg_match(self::SHELL_ENVIRONMENT_VARIABLE_KEY_PATTERN, $value) !== 1) {
            throw new \InvalidArgumentException('Invalid environment variable name '.self::displayShellEnvironmentVariableKey($value).'. Names must start with a letter or underscore and contain only letters, numbers, and underscores.');
        }

        return $value;
    }

    /**
     * Check if a string is a valid S3 bucket name.
     */
    public static function isValidS3BucketName(string $value): bool
    {
        if (preg_match(self::S3_BUCKET_NAME_PATTERN, $value) !== 1) {
            return false;
        }

        if (str_contains($value, '..') || str_contains($value, '.-') || str_contains($value, '-.')) {
            return false;
        }

        return filter_var($value, FILTER_VALIDATE_IP, FILTER_FLAG_IPV4) === false;
    }

    /**
     * Normalize and validate an environment variable key.
     */
    public static function validatedEnvironmentVariableKey(string $value, string $label = 'key'): string
    {
        $key = self::normalizeEnvironmentVariableKey($value);

        if (! self::isValidEnvironmentVariableKey($key)) {
            throw new \InvalidArgumentException(self::environmentVariableKeyMessages(label: $label)['key.regex']);
        }

        return $key;
    }

    /**
     * Rejects an environment variable value with a NUL byte. A container cannot start with one.
     *
     * @throws ValidationException
     */
    public static function rejectNulByteInEnvironmentVariableValue(?string $value): void
    {
        if ($value !== null && str_contains($value, "\0")) {
            throw ValidationException::withMessages(['value' => 'The value cannot contain a NUL character.']);
        }
    }

    /**
     * Get validation rules for Docker image repository names without tags.
     */
    public static function dockerImageNameRules(bool $required = false, int $maxLength = 255): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "max:$maxLength";
        $rules[] = 'regex:'.self::DOCKER_IMAGE_NAME_PATTERN;

        return $rules;
    }

    /**
     * Get validation rules for Docker image tags.
     */
    public static function dockerImageTagRules(bool $required = false, int $maxLength = 128): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "max:$maxLength";
        $rules[] = 'regex:'.self::DOCKER_IMAGE_TAG_PATTERN;

        return $rules;
    }

    /**
     * Get validation messages for Docker image fields.
     */
    public static function dockerImageMessages(string $nameField = 'docker_registry_image_name', string $tagField = 'docker_registry_image_tag'): array
    {
        return [
            "{$nameField}.regex" => 'The Docker registry image name must be a valid image repository without a tag and may not contain shell metacharacters.',
            "{$tagField}.regex" => 'The Docker registry image tag must be a valid Docker tag or a $VARIABLE reference and may not contain shell metacharacters.',
        ];
    }

    /**
     * Check if a string is a valid Docker image repository name without a tag.
     */
    public static function isValidDockerImageName(?string $value): bool
    {
        if (blank($value)) {
            return true;
        }

        return preg_match(self::DOCKER_IMAGE_NAME_PATTERN, $value) === 1;
    }

    /**
     * Check if a string is a safe health check host: a hostname or IPv4 address, or an IPv6 address
     * with or without brackets (::1, [::1]).
     */
    public static function isValidHealthCheckHost(?string $value): bool
    {
        if (! is_string($value)) {
            return false;
        }

        if (preg_match('/^[a-zA-Z0-9.\-_]+$/', $value) === 1) {
            return true;
        }

        return preg_match('/^(?:\[[0-9a-fA-F:.]+\]|[0-9a-fA-F:.]+)$/', $value) === 1
            && filter_var(trim($value, '[]'), FILTER_VALIDATE_IP, FILTER_FLAG_IPV6) !== false;
    }

    /**
     * Check if a string is a valid Docker image tag.
     *
     * Set $allowVariables to false where Docker Compose does not fill in the tag,
     * for example for images that Coolify runs with docker run.
     */
    public static function isValidDockerImageTag(?string $value, bool $allowVariables = true): bool
    {
        if (blank($value)) {
            return true;
        }

        return preg_match($allowVariables ? self::DOCKER_IMAGE_TAG_PATTERN : self::DOCKER_IMAGE_LITERAL_TAG_PATTERN, $value) === 1;
    }

    /**
     * Get validation rules for database identifier fields (username, database name).
     *
     * Set $enforcePattern to false to skip the regex check (for example when
     * re-validating a legacy value on an existing record that has not been
     * changed by the user). The length and type rules are always applied.
     */
    public static function databaseIdentifierRules(bool $required = true, int $minLength = 1, int $maxLength = 63, bool $enforcePattern = true): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "min:$minLength";
        $rules[] = "max:$maxLength";

        if ($enforcePattern) {
            $rules[] = 'regex:'.self::DB_IDENTIFIER_PATTERN;
        }

        return $rules;
    }

    /**
     * Get validation rules for SSH username fields.
     */
    public static function serverUsernameRules(bool $required = true): array
    {
        return [
            $required ? 'required' : 'nullable',
            'string',
            'regex:'.self::SERVER_USERNAME_PATTERN,
        ];
    }

    /**
     * Get validation messages for SSH username fields.
     */
    public static function serverUsernameMessages(string $field = 'user', string $label = 'User'): array
    {
        return [
            "{$field}.regex" => "The {$label} may only contain letters, numbers, dots, hyphens, and underscores.",
        ];
    }

    /**
     * Get validation messages for database identifier fields.
     */
    public static function databaseIdentifierMessages(string $field, string $label = ''): array
    {
        $label = $label ?: $field;

        return [
            "{$field}.regex" => "The {$label} may only contain letters, digits, and underscores, and must start with a letter or underscore.",
            "{$field}.min" => "The {$label} must be at least :min character.",
            "{$field}.max" => "The {$label} may not be greater than :max characters.",
        ];
    }

    /**
     * Get validation rules for database password fields.
     *
     * Set $enforcePattern to false to skip the regex check (for example when
     * re-validating a legacy value on an existing record that has not been
     * changed by the user). The length and type rules are always applied.
     */
    public static function databasePasswordRules(bool $required = true, int $minLength = 1, int $maxLength = 128, bool $enforcePattern = true): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "min:$minLength";
        $rules[] = "max:$maxLength";

        if ($enforcePattern) {
            $rules[] = 'regex:'.self::DB_PASSWORD_PATTERN;
        }

        return $rules;
    }

    /**
     * Get validation messages for database password fields.
     */
    public static function databasePasswordMessages(string $field, string $label = ''): array
    {
        $label = $label ?: $field;

        return [
            "{$field}.regex" => "The {$label} may not contain shell-unsafe characters (backtick, \$, ;, |, &, <, >, \\, quotes, spaces, or control characters).",
            "{$field}.min" => "The {$label} must be at least :min character.",
            "{$field}.max" => "The {$label} may not be greater than :max characters.",
        ];
    }

    /**
     * Check if a string is a valid database identifier.
     */
    public static function isValidDatabaseIdentifier(string $value): bool
    {
        return preg_match(self::DB_IDENTIFIER_PATTERN, $value) === 1;
    }

    /**
     * Check if a string is the name of a PostgreSQL database that a backup can be restored into.
     */
    public static function isValidPostgresRestoreDatabase(string $value): bool
    {
        return preg_match(self::POSTGRES_RESTORE_DATABASE_PATTERN, $value) === 1;
    }

    /**
     * Get validation rules for name fields
     *
     * Set $nullable to false for optional fields that may be left out but not set to null.
     */
    public static function nameRules(bool $required = true, int $minLength = 3, int $maxLength = 255, bool $nullable = true): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } elseif ($nullable) {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "min:$minLength";
        $rules[] = "max:$maxLength";
        $rules[] = 'regex:'.self::NAME_PATTERN;

        return $rules;
    }

    /**
     * Get validation rules for description fields
     */
    public static function descriptionRules(bool $required = false, int $maxLength = 255): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "max:$maxLength";
        $rules[] = 'regex:'.self::DESCRIPTION_PATTERN;

        return $rules;
    }

    /**
     * Get validation messages for name fields
     */
    public static function nameMessages(): array
    {
        return [
            'name.regex' => 'The name may only contain letters (including Unicode), numbers, spaces, and these characters: - _ . / @ & ( ) # , : +',
            'name.min' => 'The name must be at least :min characters.',
            'name.max' => 'The name may not be greater than :max characters.',
        ];
    }

    /**
     * Get validation messages for description fields
     */
    public static function descriptionMessages(): array
    {
        return [
            'description.regex' => "The description may only contain letters (including Unicode), numbers, spaces, and common punctuation: - _ . , ! ? ( ) ' \" + = * / @ &",
            'description.max' => 'The description may not be greater than :max characters.',
        ];
    }

    /**
     * Get validation rules for file path fields (dockerfile location, docker compose location)
     */
    public static function filePathRules(int $maxLength = 255): array
    {
        return ['nullable', 'string', 'max:'.$maxLength, 'regex:'.self::FILE_PATH_PATTERN];
    }

    /**
     * Get validation messages for file path fields
     */
    public static function filePathMessages(string $field = 'dockerfileLocation', string $label = 'Dockerfile'): array
    {
        return [
            "{$field}.regex" => "The {$label} location must be a valid path starting with / and containing only alphanumeric characters, dots, hyphens, underscores, slashes, @, ~, and +.",
        ];
    }

    /**
     * Get validation rules for directory path fields (base_directory, publish_directory)
     */
    public static function directoryPathRules(int $maxLength = 255): array
    {
        return ['nullable', 'string', 'max:'.$maxLength, 'regex:'.self::DIRECTORY_PATH_PATTERN];
    }

    /**
     * Normalize a typed directory path to the form that DIRECTORY_PATH_PATTERN expects:
     * "apps/web/" becomes "/apps/web", and an empty value becomes "/".
     */
    public static function normalizeDirectoryPath(?string $path): string
    {
        $path = trim(trim((string) $path), '/');

        return '/'.$path;
    }

    /**
     * Get validation rules for Docker build target fields
     */
    public static function dockerTargetRules(int $maxLength = 128): array
    {
        return ['nullable', 'string', 'max:'.$maxLength, 'regex:'.self::DOCKER_TARGET_PATTERN];
    }

    /**
     * Get validation rules for shell-safe command fields
     */
    public static function shellSafeCommandRules(int $maxLength = 1000): array
    {
        return ['nullable', 'string', 'max:'.$maxLength, 'regex:'.self::SHELL_SAFE_COMMAND_PATTERN];
    }

    /**
     * Get validation rules for comma-separated application URL fields.
     */
    public static function applicationDomainRules(int $maxLength = 2048): array
    {
        return [
            'nullable',
            'string',
            'max:'.$maxLength,
            function (string $attribute, mixed $value, \Closure $fail): void {
                foreach (self::validateApplicationDomains($value) as $error) {
                    $fail($error);
                }
            },
        ];
    }

    /**
     * Validate a comma-separated list of application URLs.
     *
     * @return array<int, string>
     */
    public static function validateApplicationDomains(mixed $value): array
    {
        if (blank($value)) {
            return [];
        }

        if (! is_string($value)) {
            return ['The domains field must be a string.'];
        }

        $errors = [];
        foreach (self::applicationDomainList($value) as $url) {
            if (preg_match(self::APPLICATION_DOMAIN_FORBIDDEN_PATTERN, $url) === 1) {
                $errors[] = "Invalid URL: {$url}";

                continue;
            }

            if (! isValidDomainUrl($url)) {
                $errors[] = "Invalid URL: {$url}";

                continue;
            }

            $scheme = parse_url($url, PHP_URL_SCHEME) ?? '';
            if (! in_array(strtolower($scheme), ['http', 'https'], true)) {
                $errors[] = "Invalid URL scheme: {$scheme} for URL: {$url}. Only http and https are supported.";

                continue;
            }

            $host = parse_url($url, PHP_URL_HOST);
            if (blank($host)) {
                $errors[] = "Invalid URL: {$url}";

                continue;
            }

            $port = parse_url($url, PHP_URL_PORT);
            if ($port !== null && ($port < 1 || $port > 65535)) {
                $errors[] = "Invalid port for URL: {$url}. The port must be between 1 and 65535.";

                continue;
            }

            $unwrappedHost = trim((string) $host, '[]');
            if (! str_contains($unwrappedHost, '.') && filter_var($unwrappedHost, FILTER_VALIDATE_IP) === false) {
                $errors[] = "Invalid URL: {$url}. The hostname must be a fully qualified domain name.";
            }
        }

        return $errors;
    }

    /**
     * Normalize a comma-separated application URL list for storage.
     */
    public static function normalizeApplicationDomains(?string $value): ?string
    {
        $urls = self::applicationDomainList($value);

        if ($urls === []) {
            return null;
        }

        return collect($urls)
            ->map(fn (string $url) => self::normalizeApplicationDomainUrl($url))
            ->implode(',');
    }

    /**
     * Normalize URL components that are case-insensitive while preserving
     * case-sensitive path, query, and fragment components.
     */
    public static function normalizeApplicationDomainUrl(string $url): string
    {
        $components = parse_url($url);

        if ($components === false) {
            return $url;
        }

        $normalized = '';

        if (isset($components['scheme'])) {
            $normalized .= strtolower($components['scheme']).'://';
        }

        if (isset($components['user'])) {
            $normalized .= $components['user'];

            if (isset($components['pass'])) {
                $normalized .= ':'.$components['pass'];
            }

            $normalized .= '@';
        }

        if (isset($components['host'])) {
            $normalized .= strtolower($components['host']);
        }

        if (isset($components['port'])) {
            $normalized .= ':'.$components['port'];
        }

        if (isset($components['path'])) {
            $normalized .= $components['path'];
        }

        if (array_key_exists('query', $components)) {
            $normalized .= '?'.$components['query'];
        }

        if (array_key_exists('fragment', $components)) {
            $normalized .= '#'.$components['fragment'];
        }

        return $normalized;
    }

    /**
     * Split a comma-separated application URL list into trimmed URL strings.
     *
     * @return array<int, string>
     */
    public static function applicationDomainList(?string $value): array
    {
        if (blank($value)) {
            return [];
        }

        return str($value)
            ->replaceStart(',', '')
            ->replaceEnd(',', '')
            ->trim()
            ->explode(',')
            ->map(fn (string $url) => trim($url))
            ->filter(fn (string $url) => filled($url))
            ->values()
            ->all();
    }

    /**
     * Get validation rules for Docker volume name fields
     */
    public static function volumeNameRules(bool $required = true, int $maxLength = 255): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "max:$maxLength";
        $rules[] = 'regex:'.self::VOLUME_NAME_PATTERN;

        return $rules;
    }

    /**
     * Get validation messages for volume name fields
     */
    public static function volumeNameMessages(string $field = 'name'): array
    {
        return [
            "{$field}.regex" => 'The volume name must start with an alphanumeric character and contain only alphanumeric characters, dots, hyphens, and underscores.',
        ];
    }

    /**
     * Pattern for port mappings with optional IP binding and protocol suffix on either side.
     * Format: [ip:]port[:ip:port] where IP is IPv4 or [IPv6], port can be a range, protocol suffix optional.
     * Examples: 8080:80, 127.0.0.1:8080:80, [::1]::80/udp, 127.0.0.1:8080:80/tcp
     */
    public const PORT_MAPPINGS_PATTERN = '/^
        (?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?  # optional IP
        (?:\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?)?                         # optional host port
        :
        (?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?  # optional IP
        \d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?                              # container port
        (?:,
            (?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?
            (?:\d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?)?
            :
            (?:(?:\d{1,3}\.\d{1,3}\.\d{1,3}\.\d{1,3}|\[[\da-fA-F:]+\]):)?
            \d+(?:-\d+)?(?:\/(?:tcp|udp|sctp))?
        )*
    $/xD';

    /**
     * Get validation rules for container name fields
     */
    public static function containerNameRules(int $maxLength = 255): array
    {
        return ['string', 'max:'.$maxLength, 'regex:'.self::CONTAINER_NAME_PATTERN];
    }

    /**
     * Get validation rules for port mapping fields
     */
    public static function portMappingRules(): array
    {
        return ['nullable', 'string', 'regex:'.self::PORT_MAPPINGS_PATTERN];
    }

    /**
     * Get validation messages for port mapping fields
     */
    public static function portMappingMessages(string $field = 'portsMappings'): array
    {
        return [
            "{$field}.regex" => 'Port mappings must be a comma-separated list of port pairs or ranges with optional IP and protocol (e.g. 3000:3000, 8080:80/udp, 127.0.0.1:8080:80, [::1]::80).',
        ];
    }

    /**
     * Get the rules for the build pack and the port of a new application from a Git repository.
     *
     * @return array{build_pack: string, port: string}
     */
    public static function newGitApplicationRules(): array
    {
        return [
            'build_pack' => 'required|string|in:'.implode(',', array_column(BuildPackTypes::cases(), 'value')),
            'port' => 'required|integer|between:1,65535',
        ];
    }

    /**
     * Get validation rules for exposed ports: a comma-separated list of ports from 1 to 65535.
     */
    public static function exposedPortsRules(): array
    {
        return ['string', 'regex:/^(\d+)(,\d+)*$/', function (string $attribute, mixed $value, \Closure $fail): void {
            foreach (explode(',', (string) $value) as $port) {
                if ((int) $port < 1 || (int) $port > 65535) {
                    $fail('Each exposed port must be between 1 and 65535.');

                    return;
                }
            }
        }];
    }

    /**
     * Get validation rules for a CPU limit: a number (integer or decimal), 0 for no limit.
     */
    public static function cpuLimitRules(): array
    {
        return ['string', 'regex:/^\d*\.?\d+$/'];
    }

    /**
     * Get validation rules for a CPU set: CPU numbers or ranges, for example 0-2 or 0,1,3.
     */
    public static function cpusetRules(): array
    {
        return ['string', 'regex:/^\d+([,-]\d+)*$/'];
    }

    /**
     * Get validation rules for the container path of a persistent volume:
     * an absolute path with safe characters and without '..' segments.
     */
    public static function volumeMountPathRules(): array
    {
        return ['string', 'max:255', 'regex:'.self::DIRECTORY_PATH_PATTERN, 'not_regex:#(^|/)\.\.(/|$)#'];
    }

    /**
     * Get validation messages for the container path of a persistent volume.
     */
    public static function volumeMountPathMessages(string $field = 'mount_path'): array
    {
        return [
            "{$field}.regex" => 'The mount path must be an absolute path (start with /) and contain only letters, numbers, and . _ - / ~ @ +.',
            "{$field}.not_regex" => "The mount path must not contain '..' segments.",
        ];
    }

    /**
     * Check if a string is a valid Docker container name.
     */
    public static function isValidContainerName(string $name): bool
    {
        return preg_match(self::CONTAINER_NAME_PATTERN, $name) === 1;
    }

    /**
     * Get validation rules for Docker network name fields
     */
    public static function dockerNetworkRules(bool $required = true, int $maxLength = 255): array
    {
        $rules = [];

        if ($required) {
            $rules[] = 'required';
        } else {
            $rules[] = 'nullable';
        }

        $rules[] = 'string';
        $rules[] = "max:$maxLength";
        $rules[] = 'regex:'.self::DOCKER_NETWORK_PATTERN;

        return $rules;
    }

    /**
     * Get validation messages for Docker network name fields
     */
    public static function dockerNetworkMessages(string $field = 'network'): array
    {
        return [
            "{$field}.regex" => 'The network name must start with an alphanumeric character and contain only alphanumeric characters, dots, hyphens, and underscores.',
        ];
    }

    /**
     * Check if a string is a valid Docker network name.
     */
    public static function isValidDockerNetwork(string $name): bool
    {
        return preg_match(self::DOCKER_NETWORK_PATTERN, $name) === 1;
    }

    /**
     * Get combined validation messages for both name and description fields
     */
    public static function combinedMessages(): array
    {
        return array_merge(self::nameMessages(), self::descriptionMessages());
    }
}
