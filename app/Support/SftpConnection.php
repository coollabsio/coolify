<?php

namespace App\Support;

use RuntimeException;

/**
 * An SFTP connection to a backup storage through the OpenSSH client (`ssh -s sftp`). OpenSSH negotiates a post-quantum
 * key exchange (mlkem768x25519-sha256, sntrup761x25519-sha512) when the server supports one. This class speaks SFTP
 * version 3 over the pipes of the ssh process.
 *
 * Host keys: with a saved key, ssh accepts only that key. Without one, ssh accepts the key that the server presents
 * (trust on first use), and presentedHostKey() returns it, so the caller can save it.
 */
class SftpConnection
{
    private const FXP_INIT = 1;

    private const FXP_VERSION = 2;

    private const FXP_OPEN = 3;

    private const FXP_CLOSE = 4;

    private const FXP_READ = 5;

    private const FXP_WRITE = 6;

    private const FXP_OPENDIR = 11;

    private const FXP_READDIR = 12;

    private const FXP_REMOVE = 13;

    private const FXP_MKDIR = 14;

    private const FXP_RMDIR = 15;

    private const FXP_STAT = 17;

    private const FXP_RENAME = 18;

    private const FXP_STATUS = 101;

    private const FXP_HANDLE = 102;

    private const FXP_DATA = 103;

    private const FXP_NAME = 104;

    private const FXP_ATTRS = 105;

    private const FXP_EXTENDED = 200;

    /**
     * The OpenSSH extension for a rename that replaces the destination, as rename(2) does.
     */
    private const POSIX_RENAME = 'posix-rename@openssh.com';

    private const FXF_READ = 0x01;

    private const FXF_WRITE = 0x02;

    private const FXF_CREAT = 0x08;

    private const FXF_TRUNC = 0x10;

    private const ATTR_SIZE = 0x01;

    private const ATTR_UIDGID = 0x02;

    private const ATTR_PERMISSIONS = 0x04;

    private const ATTR_ACMODTIME = 0x08;

    private const ATTR_EXTENDED = 0x80000000;

    public const STATUS_EOF = 1;

    public const STATUS_NO_SUCH_FILE = 2;

    private const STATUS_FAILURE = 4;

    private const STATUS_NAMES = [
        0 => 'SSH_FX_OK',
        1 => 'SSH_FX_EOF',
        2 => 'SSH_FX_NO_SUCH_FILE',
        3 => 'SSH_FX_PERMISSION_DENIED',
        4 => 'SSH_FX_FAILURE',
        5 => 'SSH_FX_BAD_MESSAGE',
        6 => 'SSH_FX_NO_CONNECTION',
        7 => 'SSH_FX_CONNECTION_LOST',
        8 => 'SSH_FX_OP_UNSUPPORTED',
    ];

    /**
     * Every SFTP server must support reads and writes of this size.
     */
    private const CHUNK_BYTES = 32768;

    /**
     * The number of read requests that a download keeps in flight.
     */
    private const READS_IN_FLIGHT = 32;

    /**
     * A larger packet is refused, so a broken or hostile server cannot fill the memory.
     */
    private const MAX_PACKET_BYTES = 1048576;

    /**
     * The connection fails when the server sends nothing for this long while Coolify waits for a reply.
     */
    private const STALL_SECONDS = 60;

    private const HOST_KEY_ALIAS = 'sftp-storage';

    /** @var resource|null */
    private $process = null;

    /** @var resource|null */
    private $input = null;

    /** @var resource|null */
    private $output = null;

    private ?string $directory = null;

    private string $buffer = '';

    private int $nextRequestId = 0;

    private ?string $presentedHostKey = null;

    private bool $supportsPosixRename = false;

    /**
     * Requests that are sent and have no reply yet. A reply to another ID is a protocol error.
     *
     * @var array<int, true>
     */
    private array $pendingRequests = [];

    /**
     * Replies to requests that the caller does not wait for anymore. They are dropped when they arrive.
     *
     * @var array<int, true>
     */
    private array $abandonedRequests = [];

    /**
     * Replies that arrived before the reply that the caller waits for.
     *
     * @var array<int, array{int, string}>
     */
    private array $earlyReplies = [];

    /**
     * @param  string  $host  The host name, for messages.
     * @param  string  $address  The IP to connect to.
     * @param  string|null  $pinnedHostKey  The saved host key ("ssh-ed25519 AAAA...").
     */
    public function __construct(
        private string $host,
        private string $address,
        private int $port,
        private string $username,
        private ?string $password,
        private ?string $privateKey,
        private ?string $pinnedHostKey,
        private int $timeout,
    ) {}

    public function __destruct()
    {
        $this->disconnect();
    }

    /**
     * The OpenSSH SHA256 fingerprint of a host key, as `ssh-keygen -l` prints it.
     */
    public static function fingerprint(string $hostKey): string
    {
        $blob = base64_decode(explode(' ', $hostKey)[1] ?? '', true);

        return 'SHA256:'.rtrim(base64_encode(hash('sha256', (string) $blob, true)), '=');
    }

    /**
     * The host key that the server presented, as "<key type> <base64>".
     */
    public function presentedHostKey(): ?string
    {
        return $this->presentedHostKey;
    }

    /**
     * @return array{type: 'file'|'directory'|'other'|'unknown', size: int|null, modified: int|null}|null Null when the path does not exist.
     */
    public function stat(string $path): ?array
    {
        $id = $this->send(self::FXP_STAT, self::string($path));
        [$type, $reply] = $this->reply($id);
        if ($type === self::FXP_STATUS && self::statusCode($reply) === self::STATUS_NO_SUCH_FILE) {
            return null;
        }

        return self::attributes(new SftpPacketReader($this->expect($type, $reply, self::FXP_ATTRS)));
    }

    /**
     * @return array<string, array{type: 'file'|'directory'|'other'|'unknown', size: int|null, modified: int|null}> The entries by name, without "." and "..".
     */
    public function listDirectory(string $path): array
    {
        $handle = $this->handle(self::FXP_OPENDIR, self::string($path));
        $entries = [];

        try {
            while (true) {
                [$type, $reply] = $this->reply($this->send(self::FXP_READDIR, self::string($handle)));
                if ($type === self::FXP_STATUS && self::statusCode($reply) === self::STATUS_EOF) {
                    break;
                }
                $reader = new SftpPacketReader($this->expect($type, $reply, self::FXP_NAME));
                for ($count = $reader->uint32(); $count > 0; $count--) {
                    $name = $reader->string();
                    $reader->string();
                    $attributes = self::attributes($reader);
                    if ($name !== '.' && $name !== '..') {
                        $entries[$name] = $attributes;
                    }
                }
            }
        } finally {
            $this->closeHandle($handle);
        }

        return $entries;
    }

    /**
     * Reads the file in order and passes each chunk to `$write`. It reads at most `$maxBytes` bytes.
     *
     * @param  callable(string): void  $write
     */
    public function download(string $path, callable $write, int $maxBytes): void
    {
        $handle = $this->handle(self::FXP_OPEN, self::string($path).pack('N', self::FXF_READ).pack('N', 0));
        /** @var array<int, array{id: int, length: int}> $reads */
        $reads = [];

        try {
            $offset = 0;
            $requested = 0;
            while (true) {
                while (count($reads) < self::READS_IN_FLIGHT && $requested < $maxBytes) {
                    $length = min(self::CHUNK_BYTES, $maxBytes - $requested);
                    $reads[] = ['id' => $this->send(self::FXP_READ, self::string($handle).pack('J', $requested).pack('N', $length)), 'length' => $length];
                    $requested += $length;
                }
                $read = array_shift($reads);
                if ($read === null) {
                    return;
                }
                [$type, $reply] = $this->reply($read['id']);
                if ($type === self::FXP_STATUS && self::statusCode($reply) === self::STATUS_EOF) {
                    return;
                }
                $data = (new SftpPacketReader($this->expect($type, $reply, self::FXP_DATA)))->string();
                if (strlen($data) > $read['length']) {
                    throw new RuntimeException('The SFTP server sent more data than Coolify asked for.');
                }
                $write($data);
                $offset += strlen($data);
                if (strlen($data) < $read['length']) {
                    // A short read: the next reads start at the wrong offset, so read again from here.
                    $this->abandon($reads);
                    $reads = [];
                    $requested = $offset;
                }
            }
        } finally {
            $this->abandon($reads);
            $this->closeHandle($handle);
        }
    }

    /**
     * Writes the stream to the file, and replaces the file when it exists.
     *
     * @param  resource  $contents
     */
    public function upload(string $path, $contents): void
    {
        $handle = $this->handle(self::FXP_OPEN, self::string($path).pack('N', self::FXF_WRITE | self::FXF_CREAT | self::FXF_TRUNC).pack('N', 0));

        try {
            $offset = 0;
            while (! feof($contents)) {
                $chunk = fread($contents, self::CHUNK_BYTES);
                if ($chunk === false) {
                    throw new RuntimeException('Coolify could not read the file to upload.');
                }
                if ($chunk === '') {
                    continue;
                }
                $this->status($this->send(self::FXP_WRITE, self::string($handle).pack('J', $offset).self::string($chunk)));
                $offset += strlen($chunk);
            }
        } catch (\Throwable $exception) {
            $this->closeHandle($handle);

            throw $exception;
        }
        // The server can write the data only on close, so a failed close is a failed upload.
        $this->status($this->send(self::FXP_CLOSE, self::string($handle)));
    }

    public function remove(string $path): void
    {
        $this->status($this->send(self::FXP_REMOVE, self::string($path)));
    }

    public function makeDirectory(string $path): void
    {
        $this->status($this->send(self::FXP_MKDIR, self::string($path).pack('N', 0)));
    }

    /**
     * The server refuses a directory that is not empty.
     */
    public function removeDirectory(string $path): void
    {
        $this->status($this->send(self::FXP_RMDIR, self::string($path)));
    }

    /**
     * Replaces a file at the destination, as Flysystem expects of a move. The rename of SFTP version 3 refuses an
     * existing destination, so without the OpenSSH extension the file at the destination is removed first, and only
     * after the server refused the rename for it.
     */
    public function rename(string $source, string $destination): void
    {
        $this->connect();
        if ($this->supportsPosixRename) {
            $this->status($this->send(self::FXP_EXTENDED, self::string(self::POSIX_RENAME).self::string($source).self::string($destination)));

            return;
        }

        try {
            $this->status($this->send(self::FXP_RENAME, self::string($source).self::string($destination)));
        } catch (SftpRequestFailed $exception) {
            // SFTP version 3 servers return SSH_FX_FAILURE for an existing destination.
            if ($exception->status !== self::STATUS_FAILURE || $source === $destination
                || ($this->stat($source)['type'] ?? null) !== 'file' || ($this->stat($destination)['type'] ?? null) !== 'file') {
                throw $exception;
            }
            $this->remove($destination);
            $this->status($this->send(self::FXP_RENAME, self::string($source).self::string($destination)));
        }
    }

    public function disconnect(): void
    {
        if (is_resource($this->input)) {
            fclose($this->input);
        }
        if (is_resource($this->output)) {
            fclose($this->output);
        }
        if (is_resource($this->process)) {
            // ssh ends when its input closes. A server that does not answer anymore must not block Coolify.
            $deadline = microtime(true) + 2;
            while (proc_get_status($this->process)['running'] && microtime(true) < $deadline) {
                usleep(20000);
            }
            if (proc_get_status($this->process)['running']) {
                proc_terminate($this->process);
            }
            proc_close($this->process);
        }
        $this->input = $this->output = $this->process = null;
        $this->buffer = '';
        $this->earlyReplies = $this->abandonedRequests = $this->pendingRequests = [];
        $this->removePrivateDirectory();
    }

    /**
     * The ssh command line. It reads its files from `$directory`.
     *
     * @return array<int, string>
     */
    public function command(string $directory): array
    {
        $options = [
            'UserKnownHostsFile' => $directory.'/known_hosts',
            'GlobalKnownHostsFile' => '/dev/null',
            'HostKeyAlias' => self::HOST_KEY_ALIAS,
            'StrictHostKeyChecking' => $this->pinnedHostKey !== null ? 'yes' : 'accept-new',
            'UpdateHostKeys' => 'no',
            'HashKnownHosts' => 'no',
            'CheckHostIP' => 'no',
            'ConnectTimeout' => (string) $this->timeout,
            'ServerAliveInterval' => '15',
            'ServerAliveCountMax' => '4',
            'ClearAllForwardings' => 'yes',
            'ForwardAgent' => 'no',
            'ForwardX11' => 'no',
            'ControlMaster' => 'no',
            'ControlPath' => 'none',
            'IdentityAgent' => 'none',
            // ERROR hides why a key exchange failed ("Unable to negotiate ..."). connectionLost() drops the INFO notes.
            'LogLevel' => 'INFO',
        ];
        if ($this->pinnedHostKey !== null) {
            // Ask for the type of the saved key, else a server with several keys can present another one.
            $options['HostKeyAlgorithms'] = self::hostKeyAlgorithms($this->pinnedHostKey);
        }
        $options += $this->privateKey !== null
            ? ['BatchMode' => 'yes', 'PreferredAuthentications' => 'publickey', 'IdentitiesOnly' => 'yes', 'IdentityFile' => $directory.'/identity']
            : ['BatchMode' => 'no', 'PreferredAuthentications' => 'password,keyboard-interactive', 'PubkeyAuthentication' => 'no', 'NumberOfPasswordPrompts' => '1'];

        $command = ['ssh', '-F', '/dev/null'];
        foreach ($options as $name => $value) {
            array_push($command, '-o', "{$name}={$value}");
        }

        return [...$command, '-p', (string) $this->port, '-l', $this->username, '-s', '--', $this->address, 'sftp'];
    }

    private function connect(): void
    {
        if ($this->process !== null) {
            return;
        }

        $directory = $this->createPrivateDirectory();
        $environment = ['PATH' => getenv('PATH') ?: '/usr/local/bin:/usr/bin:/bin', 'HOME' => getenv('HOME') ?: $directory];
        if ($this->pinnedHostKey !== null) {
            // One known_hosts line: a line break or a marker such as @cert-authority must not get into the file.
            if (preg_match('/^[a-z0-9@.-]+ [A-Za-z0-9+\/]+={0,2}$/i', $this->pinnedHostKey) !== 1) {
                $this->removePrivateDirectory();

                throw new SftpConnectionFailed('The saved SFTP host key is not valid. Reset it in the storage settings.');
            }
            $this->writePrivateFile('known_hosts', self::HOST_KEY_ALIAS.' '.$this->pinnedHostKey."\n", 0600);
        }
        if ($this->privateKey !== null) {
            $this->writePrivateFile('identity', rtrim(str_replace("\r\n", "\n", $this->privateKey))."\n", 0600);
        } else {
            // ssh reads the password from this program. The password stays in the environment of the process.
            $this->writePrivateFile('askpass', "#!/bin/sh\nprintf '%s\\n' \"\$COOLIFY_SFTP_PASSWORD\"\n", 0700);
            $environment += ['SSH_ASKPASS' => $directory.'/askpass', 'SSH_ASKPASS_REQUIRE' => 'force', 'COOLIFY_SFTP_PASSWORD' => (string) $this->password];
        }

        $process = proc_open($this->command($directory), [0 => ['pipe', 'r'], 1 => ['pipe', 'w'], 2 => ['file', $directory.'/stderr', 'w']], $pipes, $directory, $environment);
        if (! is_resource($process)) {
            $this->removePrivateDirectory();

            throw new SftpConnectionFailed('Coolify could not start the ssh client.');
        }
        $this->process = $process;
        [$this->input, $this->output] = $pipes;

        try {
            $this->write(pack('NCN', 5, self::FXP_INIT, 3));
            [$type, $payload] = $this->packet();
            if ($type !== self::FXP_VERSION) {
                throw new SftpConnectionFailed('The server did not start the SFTP subsystem.');
            }
            $version = strlen($payload) >= 4 ? unpack('N', $payload)[1] : null;
            if ($version !== 3) {
                throw new SftpConnectionFailed('The SFTP server does not support SFTP version 3.');
            }
            $this->supportsPosixRename = self::extensions(substr($payload, 4))[self::POSIX_RENAME] ?? false;
        } catch (\Throwable $exception) {
            $this->disconnect();

            throw $exception;
        }

        $this->presentedHostKey = $this->pinnedHostKey ?? $this->knownHostKey($directory);
        // ssh is logged in, so it does not need the key or the password program anymore. A killed worker skips
        // __destruct, and these files must not stay on the disk then. known_hosts stays: a rekey checks the host key again.
        @unlink($directory.'/identity');
        @unlink($directory.'/askpass');
    }

    /**
     * The key that ssh accepted on the first connection and wrote to the known hosts file.
     */
    private function knownHostKey(string $directory): ?string
    {
        $fields = preg_split('/\s+/', trim((string) @file_get_contents($directory.'/known_hosts')));

        return count($fields) >= 3 ? $fields[1].' '.$fields[2] : null;
    }

    private static function hostKeyAlgorithms(string $hostKey): string
    {
        $type = explode(' ', $hostKey)[0];

        return $type === 'ssh-rsa' ? 'rsa-sha2-512,rsa-sha2-256,ssh-rsa' : $type;
    }

    private function send(int $type, string $payload): int
    {
        $this->connect();
        $id = $this->nextRequestId++ & 0xFFFFFFFF;
        $this->write(pack('NCN', strlen($payload) + 5, $type, $id).$payload);
        $this->pendingRequests[$id] = true;

        return $id;
    }

    /**
     * @return array{int, string} The type and the payload after the request ID.
     */
    private function reply(int $id): array
    {
        if (isset($this->earlyReplies[$id])) {
            $reply = $this->earlyReplies[$id];
            unset($this->earlyReplies[$id]);

            return $reply;
        }
        while (true) {
            [$type, $payload] = $this->packet();
            if (strlen($payload) < 4) {
                $this->disconnect();

                throw new SftpConnectionFailed('The SFTP server sent a reply without a request ID.');
            }
            $replyId = unpack('N', $payload)[1];
            if (! isset($this->pendingRequests[$replyId])) {
                // Only replies to sent requests are kept, so a faulty server cannot fill the memory with replies.
                $this->disconnect();

                throw new SftpConnectionFailed('The SFTP server sent a reply to a request that Coolify did not send.');
            }
            unset($this->pendingRequests[$replyId]);
            $rest = substr($payload, 4);
            if ($replyId === $id) {
                return [$type, $rest];
            }
            if (isset($this->abandonedRequests[$replyId])) {
                unset($this->abandonedRequests[$replyId]);
            } else {
                $this->earlyReplies[$replyId] = [$type, $rest];
            }
        }
    }

    /**
     * @param  array<int, array{id: int, length: int}>  $requests
     */
    private function abandon(array $requests): void
    {
        foreach ($requests as $request) {
            if (isset($this->earlyReplies[$request['id']])) {
                unset($this->earlyReplies[$request['id']]);
            } else {
                $this->abandonedRequests[$request['id']] = true;
            }
        }
    }

    private function handle(int $type, string $payload): string
    {
        [$replyType, $reply] = $this->reply($this->send($type, $payload));

        return (new SftpPacketReader($this->expect($replyType, $reply, self::FXP_HANDLE)))->string();
    }

    private function closeHandle(string $handle): void
    {
        if ($this->process === null) {
            return;
        }
        try {
            $this->status($this->send(self::FXP_CLOSE, self::string($handle)));
        } catch (SftpRequestFailed) {
            // The file or directory is done; a failed close changes nothing for the caller.
        }
    }

    private function status(int $id): void
    {
        [$type, $reply] = $this->reply($id);
        if (self::statusCode($this->expect($type, $reply, self::FXP_STATUS)) !== 0) {
            $this->fail($reply);
        }
    }

    /**
     * Returns the payload when the reply has the expected type, and throws the error of a status reply.
     */
    private function expect(int $type, string $reply, int $expected): string
    {
        if ($type === $expected) {
            return $reply;
        }
        if ($type !== self::FXP_STATUS) {
            throw new SftpConnectionFailed("The SFTP server sent an unexpected reply (type {$type}).");
        }

        $this->fail($reply);
    }

    private function fail(string $statusReply): never
    {
        $reader = new SftpPacketReader($statusReply);
        $code = $reader->uint32();
        $message = $reader->remaining() >= 4 ? $reader->string() : '';
        $name = self::STATUS_NAMES[$code] ?? "SSH_FX_{$code}";

        throw new SftpRequestFailed($code, $message === '' ? $name : "{$name}: {$message}");
    }

    /**
     * The extension pairs (name, data) that follow the version in the reply to the SFTP init.
     *
     * @return array<string, true>
     */
    private static function extensions(string $data): array
    {
        $reader = new SftpPacketReader($data);
        $extensions = [];
        try {
            while ($reader->remaining() > 0) {
                $name = $reader->string();
                $reader->string();
                $extensions[$name] = true;
            }
        } catch (SftpConnectionFailed) {
            // A malformed list counts as no more extensions.
        }

        return $extensions;
    }

    private static function statusCode(string $reply): ?int
    {
        return strlen($reply) >= 4 ? unpack('N', $reply)[1] : null;
    }

    /**
     * The type is "unknown" when the server leaves out the permissions, which SFTP v3 allows.
     *
     * @return array{type: 'file'|'directory'|'other'|'unknown', size: int|null, modified: int|null}
     */
    private static function attributes(SftpPacketReader $reader): array
    {
        $flags = $reader->uint32();
        $size = $flags & self::ATTR_SIZE ? $reader->uint64() : null;
        if ($flags & self::ATTR_UIDGID) {
            $reader->uint32();
            $reader->uint32();
        }
        $permissions = $flags & self::ATTR_PERMISSIONS ? $reader->uint32() : null;
        $modified = null;
        if ($flags & self::ATTR_ACMODTIME) {
            $reader->uint32();
            $modified = $reader->uint32();
        }
        if ($flags & self::ATTR_EXTENDED) {
            for ($count = $reader->uint32(); $count > 0; $count--) {
                $reader->string();
                $reader->string();
            }
        }
        $type = match ($permissions === null ? null : $permissions & 0170000) {
            null => 'unknown',
            0100000 => 'file',
            0040000 => 'directory',
            default => 'other',
        };

        return ['type' => $type, 'size' => $size, 'modified' => $modified];
    }

    private static function string(string $value): string
    {
        return pack('N', strlen($value)).$value;
    }

    /**
     * @return array{int, string} The type and the payload.
     */
    private function packet(): array
    {
        $length = unpack('N', $this->read(4))[1];
        if ($length < 1 || $length > self::MAX_PACKET_BYTES) {
            // The rest of the packet stays in the pipe, so the next reply cannot be read anymore.
            $this->disconnect();

            throw new SftpConnectionFailed('The SFTP server sent a packet with an invalid length.');
        }
        $packet = $this->read($length);

        return [ord($packet[0]), substr($packet, 1)];
    }

    private function read(int $bytes): string
    {
        while (strlen($this->buffer) < $bytes) {
            $this->waitForOutput();
            $chunk = fread($this->output, 65536);
            if ($chunk === false || ($chunk === '' && feof($this->output))) {
                throw $this->connectionLost('The SFTP connection closed.');
            }
            $this->buffer .= $chunk;
        }
        $data = substr($this->buffer, 0, $bytes);
        $this->buffer = substr($this->buffer, $bytes);

        return $data;
    }

    /**
     * Waits until ssh sends data. A signal (for example SIGTERM from Horizon to a worker that finishes its job)
     * stops select() early with EINTR, so the wait continues until the rest of the time is over.
     */
    private function waitForOutput(): void
    {
        $deadline = hrtime(true) + self::STALL_SECONDS * 1_000_000_000;
        while (($remaining = $deadline - hrtime(true)) > 0) {
            $read = [$this->output];
            $write = $except = null;
            $error = 'stream_select() failed.';
            set_error_handler(function (int $level, string $message) use (&$error): bool {
                $error = $message;

                return true;
            });
            try {
                $ready = stream_select($read, $write, $except, intdiv($remaining, 1_000_000_000), intdiv($remaining % 1_000_000_000, 1000));
            } finally {
                restore_error_handler();
            }
            if ($ready > 0) {
                return;
            }
            if ($ready === false && ! str_contains($error, 'Interrupted system call')) {
                throw $this->connectionLost($error);
            }
        }

        throw $this->connectionLost('The SFTP server did not answer within '.self::STALL_SECONDS.' seconds.');
    }

    private function write(string $data): void
    {
        while ($data !== '') {
            $written = @fwrite($this->input, $data);
            if ($written === false || $written === 0) {
                throw $this->connectionLost('The SFTP connection closed.');
            }
            $data = substr($data, $written);
        }
    }

    /**
     * The error of ssh (refused, timed out, permission denied, host key) when it wrote one.
     */
    private function connectionLost(string $fallback): RuntimeException
    {
        $output = $this->directory !== null ? (string) @file_get_contents($this->directory.'/stderr') : '';
        $error = trim(implode("\n", array_filter(
            preg_split('/\r?\n/', $output),
            // "** WARNING: connection is not using a post-quantum key exchange algorithm" and its notes.
            fn (string $line): bool => ! str_starts_with($line, 'Warning: Permanently added') && ! str_starts_with($line, '** '),
        )));
        $this->disconnect();
        // A server that no longer offers the type of the saved key also changed its host key.
        if ($this->pinnedHostKey !== null && (str_contains($error, 'Host key verification failed') || str_contains($error, 'no matching host key type found'))) {
            return SftpHostKeyChanged::atHost($this->host, new RuntimeException($error));
        }

        return new SftpConnectionFailed($error !== '' ? $error : $fallback);
    }

    private function createPrivateDirectory(): string
    {
        $directory = rtrim(sys_get_temp_dir(), '/').'/coolify-sftp-'.bin2hex(random_bytes(8));
        if (! @mkdir($directory, 0700)) {
            throw new SftpConnectionFailed('Coolify could not create a temporary directory for the SFTP connection.');
        }

        return $this->directory = $directory;
    }

    private function writePrivateFile(string $name, string $contents, int $mode): void
    {
        $path = $this->directory.'/'.$name;
        if (file_put_contents($path, $contents) === false || ! chmod($path, $mode)) {
            throw new SftpConnectionFailed('Coolify could not write a temporary file for the SFTP connection.');
        }
    }

    private function removePrivateDirectory(): void
    {
        if ($this->directory === null) {
            return;
        }
        foreach (['known_hosts', 'identity', 'askpass', 'stderr'] as $name) {
            @unlink($this->directory.'/'.$name);
        }
        @rmdir($this->directory);
        $this->directory = null;
    }
}
