<?php

// Writes cron.json with the answers of the PHP library: php backend/internal/schedule/testdata/generate.php
require __DIR__.'/../../../../vendor/autoload.php';

use Cron\CronExpression;

// The library warns about impossible minutes for each date.
error_reporting(E_ALL & ~E_WARNING);

$expressions = [
    '*/5 * * * *', '7-59/13 * * * *', '0,30 * * * *', '59 23 * * *', '30 2 * * *', '0 2 * * *', '0 3 * * *', '15 1,2,3 * * *', '0 1-3 * * *', '0 */2 * * *',
    '45 0 * * *', '30 1 * * *', '0 0 * * 0', '0 0 * * 7', '*/20 * * * SUN', '10 * * * sat,Sun', '10 * * * MON-FRI', '10 * * * MON-SUN', '10 * * * 5-7', '10 * * * 6-0', '10 * * * 7-1',
    '0 * L * *', '0 * 1W * *', '0 * 31W * *', '20 * * * 7#5', '20 * * * 0#1', '20 * * * SUN#2', '20 * * * 7L', '20 * * * 1L', '0 * 29 * 0', '0 * ? * 0', '0 * 8 * ?', '40 * * MAR-OCT *', '40 * * 3,11 *',
    '40 * * * MON/2', '40 * * * */3', '40 * */10 * *', '0/5 * * * *', '5-1 * * * *', '61 * * * *', '* * * *', '* * * * * *', '? * * * *', '*/0 * * * *', '*/90 * * * *', '10-5/2 * * * *', '3-3/2 * * * *',
    '0 * 0 * *', '0 * * 13 *', '0 * L,1 * *', '0 * 1,15W * *', '1,2L * * * *', '10 * * * 1#6', '10 * * * 1,7L', '10 * * * L', '@daily', '@Hourly', '@midnight', 'daily', 'hourly', '@every_minute', 'x', '', " 5  *\t* * * ",
];
// The hours around clock changes, the end of a month, and a normal Sunday.
$windows = [
    ['Europe/Budapest', '2026-03-28T22:00:00Z'], ['Europe/Budapest', '2026-10-24T22:00:00Z'], ['America/New_York', '2026-03-08T04:00:00Z'], ['America/New_York', '2026-11-01T03:00:00Z'],
    ['Australia/Lord_Howe', '2026-10-03T12:00:00Z'], ['Australia/Lord_Howe', '2026-04-04T12:00:00Z'], ['UTC', '2026-02-28T22:00:00Z'], ['Asia/Kolkata', '2026-05-31T15:00:00Z'], ['UTC', '2028-02-28T20:00:00Z'],
];
$presets = ['daily' => '0 0 * * *', 'hourly' => '0 * * * *'];

$out = [];
foreach ($expressions as $text) {
    try {
        $cron = new CronExpression($presets[$text] ?? $text);
    } catch (Throwable) {
        $out[] = ['expression' => $text, 'valid' => false];

        continue;
    }
    $runs = [];
    foreach ($windows as [$zone, $from]) {
        $start = new DateTime($from)->getTimestamp();
        $due = $previous = [];
        $last = null;
        for ($i = 0; $i < 360; $i++) {
            $at = new DateTime('@'.($start + 60 * $i + 20))->setTimezone(new DateTimeZone($zone));
            if ($cron->isDue($at)) {
                $due[] = $i;
            }
            try {
                $run = intdiv($cron->getPreviousRunDate($at, allowCurrentDate: true)->getTimestamp() - $start, 60);
            } catch (Throwable) {
                $run = -1000;
            }
            // Only runs of the last ten minutes matter: the seconds of $at make the tenth one too old.
            $run = $run >= $i - 9 ? $run : null;
            if ($run !== $last) {
                $previous[] = [$i, $last = $run];
            }
        }
        try {
            $next = $cron->getNextRunDate(new DateTime('@'.($start + 20))->setTimezone(new DateTimeZone($zone)))->getTimestamp();
        } catch (Throwable) {
            $next = 0;
        }
        $runs[] = ['zone' => $zone, 'start' => $start, 'due' => $due, 'previous' => $previous, 'next' => $next];
    }
    $out[] = ['expression' => $text, 'valid' => true, 'runs' => $runs];
}
file_put_contents(__DIR__.'/cron.json', implode("\n", ['[', implode(",\n", array_map(fn ($row) => json_encode($row, JSON_UNESCAPED_SLASHES), $out)), ']', '']));
