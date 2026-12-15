<?php

namespace App\Services\DeployTriggers\Resolution;

/**
 * Reads JSON with comments and trailing commas, as tsconfig.json allows.
 */
final class Jsonc
{
    /**
     * @return array<mixed>|null null when the content is not valid JSONC
     */
    public static function decode(string $content): ?array
    {
        $json = '';
        $length = strlen($content);
        for ($i = 0; $i < $length; $i++) {
            $char = $content[$i];
            if ($char === '"') {
                $end = $i + 1;
                while ($end < $length && $content[$end] !== '"') {
                    $end += $content[$end] === '\\' ? 2 : 1;
                }
                $json .= substr($content, $i, $end - $i + 1);
                $i = $end;
            } elseif ($char === '/' && ($content[$i + 1] ?? '') === '/') {
                $newline = strpos($content, "\n", $i);
                $i = $newline === false ? $length : $newline - 1;
            } elseif ($char === '/' && ($content[$i + 1] ?? '') === '*') {
                $close = strpos($content, '*/', $i + 2);
                if ($close === false) {
                    return null;
                }
                $i = $close + 1;
                // A space keeps the token boundary, so [1/**/2] stays invalid instead of becoming [12].
                $json .= ' ';
            } else {
                // A comma before a closing bracket is a trailing comma; strings and comments are already copied or dropped.
                if ($char === '}' || $char === ']') {
                    $trimmed = rtrim($json);
                    if (str_ends_with($trimmed, ',')) {
                        $json = substr($trimmed, 0, -1);
                    }
                }
                $json .= $char;
            }
        }
        $data = json_decode($json, true);

        return is_array($data) ? $data : null;
    }
}
