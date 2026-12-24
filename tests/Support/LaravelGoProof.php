<?php

namespace Tests\Support;

use PHPUnit\Framework\Assert;
use Tests\Support\LaravelGoStubs\OutsideWorld;

/**
 * Two runtimes that do nothing are equal too. These rules fail a case that compares nothing, in the PHP run, so that a
 * green comparison always shows the behavior that its name states.
 */
final class LaravelGoProof
{
    /** @var array<string, array<string, bool>> each reply of a case file, and whether a case reached it */
    private static array $replies = [];

    /** @var array<string, array<string, true>> the cases of each case file that ran */
    private static array $ran = [];

    /**
     * Many cases share a reply, so only the case that completes a file knows the replies that no case reached.
     *
     * @return list<string>
     */
    public static function unusedReplies(string $file, string $case, int $cases, OutsideWorld $world): array
    {
        self::$replies[$file] = array_fill_keys($world->replies(true), true) + (self::$replies[$file] ?? []) + array_fill_keys($world->replies(false), false);
        self::$ran[$file][$case] = true;

        return count(self::$ran[$file]) === $cases ? array_keys(self::$replies[$file], false, true) : [];
    }

    /**
     * @param  list<string>  $rules  the rules that no call of a case file reached
     */
    public static function everyReplyWasUsed(array $rules): void
    {
        self::check($rules === [], "PHP never made a call for these replies of the case file. Correct the fixtures, or remove the reply:\n".implode("\n", $rules));
    }

    /**
     * @param  array<string, mixed>  $effects  the rows, jobs, calls and caches that the case changed
     */
    public static function somethingHappened(array $effects, bool $expected, string $what): void
    {
        $changed = array_filter($effects, fn (mixed $effect): bool => ! in_array($effect, [[], null, ['ssh' => [], 'http' => []]], true)) !== [];
        self::check($changed || ! $expected, "$what did nothing in PHP. Correct the fixtures, or state it in the case.");
        self::check(! $changed || $expected, "$what did something in PHP, but the case states that it does nothing.");
    }

    /**
     * tests/Support/LaravelGoWeb/refusals.json lists each web case that PHP refuses completely, and each reply that a case
     * has but does not need. A case that is not in the list must do what its name says.
     *
     * unchecked-pages.txt has the page files whose cases are not in the list yet. It can only get shorter: run a page with
     * UPDATE_LARAVEL_GO_WEB=1 and --group=page-<name>, check the new lines of refusals.json, and remove the page.
     *
     * @param  list<array{string, bool}>  $requests  each request with the result that PHP refused it
     * @param  list<string>  $unreached  the rules that no request of the scenario reached
     * @param  bool|null  $onlyRefusals  what the scenario states itself; the list does not repeat it
     */
    public static function matchesTheList(string $test, string $data, array $requests, array $unreached, ?bool $onlyRefusals = null): void
    {
        $file = __DIR__.'/LaravelGoWeb/refusals.json';
        $refused = $requests !== [] && ! in_array(false, array_column($requests, 1), true);
        $found = array_filter(['refused' => $refused && $onlyRefusals === null, 'unused replies' => $unreached]);
        if (getenv('UPDATE_LARAVEL_GO_WEB')) {
            $lock = fopen($file, 'c+');
            flock($lock, LOCK_EX);
            $list = json_decode((string) stream_get_contents($lock), true) ?: [];
            $list[$test][$data] = $found;
            $list = array_filter(array_map(array_filter(...), $list));
            ksort($list);
            foreach ($list as &$cases) {
                ksort($cases);
            }
            unset($cases);
            ftruncate($lock, 0);
            rewind($lock);
            fwrite($lock, self::encode($list));
            fclose($lock);

            return;
        }
        static $list = null;
        static $unchecked = null;
        $list ??= json_decode(file_get_contents($file), true, flags: JSON_THROW_ON_ERROR);
        $unchecked ??= array_map(self::page(...), file(__DIR__.'/LaravelGoWeb/unchecked-pages.txt', FILE_IGNORE_NEW_LINES));
        if (in_array(self::page($test), $unchecked, true)) {
            return;
        }
        $stated = $list[$test][$data] ?? [];
        if ($onlyRefusals !== null) {
            $stated['refused'] = $onlyRefusals ?: null;
        }
        $hint = 'Correct the case. When this is what the name of the case says, run it with UPDATE_LARAVEL_GO_WEB=1 and check the change of refusals.json.';
        self::check($refused || ! isset($stated['refused']), "PHP accepts a request of a case that says that it refuses all:\n".implode("\n", array_column(array_filter($requests, fn (array $request): bool => ! $request[1]), 0))."\n$hint");
        self::check(! $refused || isset($stated['refused']), "PHP refuses every request of this case:\n".implode("\n", array_column($requests, 0))."\n$hint");
        self::check(($found['unused replies'] ?? []) === ($stated['unused replies'] ?? []), "PHP never made a call for these replies of the case, or refusals.json lists others:\n".implode("\n", $unreached)."\n$hint");
    }

    /** The page file of a test name, for example "account profile" for "account  profile > it needs a user" and "account_profile". */
    private static function page(string $name): string
    {
        return trim(preg_replace('/[\s_-]+/', ' ', explode(' > ', $name)[0]));
    }

    /**
     * One line for each case, so that a change is easy to read.
     *
     * @param  array<string, array<string, array<string, mixed>>>  $list
     */
    private static function encode(array $list): string
    {
        $flags = JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE | JSON_THROW_ON_ERROR;
        $tests = [];
        foreach ($list as $test => $cases) {
            $lines = array_map(fn (string|int $data): string => '    '.json_encode((string) $data, $flags).': '.json_encode($cases[$data], $flags), array_keys($cases));
            $tests[] = '  '.json_encode($test, $flags).": {\n".implode(",\n", $lines)."\n  }";
        }

        return "{\n".implode(",\n", $tests)."\n}\n";
    }

    private static function check(bool $holds, string $message): void
    {
        if (! $holds) {
            Assert::fail($message);
        }
    }
}
