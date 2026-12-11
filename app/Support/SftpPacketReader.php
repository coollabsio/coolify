<?php

namespace App\Support;

/**
 * Reads the fields of an SFTP packet in order.
 */
class SftpPacketReader
{
    private int $offset = 0;

    public function __construct(private string $data) {}

    public function uint32(): int
    {
        return unpack('N', $this->take(4))[1];
    }

    public function uint64(): int
    {
        $value = unpack('J', $this->take(8))[1];
        if ($value < 0) {
            throw new SftpConnectionFailed('The SFTP server sent a value that is too large.');
        }

        return $value;
    }

    public function string(): string
    {
        return $this->take($this->uint32());
    }

    public function remaining(): int
    {
        return strlen($this->data) - $this->offset;
    }

    private function take(int $bytes): string
    {
        if ($bytes > $this->remaining()) {
            throw new SftpConnectionFailed('The SFTP server sent a packet that is too short.');
        }
        $value = substr($this->data, $this->offset, $bytes);
        $this->offset += $bytes;

        return $value;
    }
}
