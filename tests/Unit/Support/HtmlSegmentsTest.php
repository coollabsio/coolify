<?php

use App\Support\HtmlSegments;

it('turns server HTML into text segments', function (?string $html, array $expected) {
    expect(HtmlSegments::fromHtml($html))->toBe($expected);
})->with([
    'empty' => [null, []],
    'plain text' => ['Prerequisites (curl, jq) are not installed.', [['type' => 'text', 'text' => 'Prerequisites (curl, jq) are not installed.']]],
    'escaped SSH error stays text' => [
        'Error: &lt;b&gt;denied&lt;/b&gt; &amp; "quoted"',
        [['type' => 'text', 'text' => 'Error: <b>denied</b> & "quoted"']],
    ],
    'unreachable server message' => [
        'Server is not reachable. Please validate your configuration and connection.<br>Check this <a target="_blank" class="text-black underline dark:text-white" href="https://coolify.io/docs/knowledge-base/server/openssh">documentation</a> for further help. <br><br><div class="text-error">Error: Permission denied (publickey).</div>',
        [
            ['type' => 'text', 'text' => 'Server is not reachable. Please validate your configuration and connection.'],
            ['type' => 'break'],
            ['type' => 'text', 'text' => 'Check this '],
            ['type' => 'link', 'text' => 'documentation', 'href' => 'https://coolify.io/docs/knowledge-base/server/openssh', 'contrast' => true],
            ['type' => 'text', 'text' => ' for further help. '],
            ['type' => 'break'],
            ['type' => 'break'],
            ['type' => 'block', 'tag' => 'div', 'error' => true, 'children' => [['type' => 'text', 'text' => 'Error: Permission denied (publickey).']]],
        ],
    ],
    'translation with a text-helper highlight' => [
        "<span class='text-helper'>Examples</span><br>Use <span class='text-helper' onclick='x()'>https://...</span>.",
        [
            ['type' => 'highlight', 'children' => [['type' => 'text', 'text' => 'Examples']]],
            ['type' => 'break'],
            ['type' => 'text', 'text' => 'Use '],
            ['type' => 'highlight', 'children' => [['type' => 'text', 'text' => 'https://...']]],
            ['type' => 'text', 'text' => '.'],
        ],
    ],
    'span without text-helper keeps only its text' => [
        "<span class='font-bold'>bold</span>",
        [['type' => 'text', 'text' => 'bold']],
    ],
    'docker link without contrast' => [
        'Please upgrade Docker: <a target="_blank" class="underline" href="https://docs.docker.com/engine/install/#server">documentation</a>.',
        [
            ['type' => 'text', 'text' => 'Please upgrade Docker: '],
            ['type' => 'link', 'text' => 'documentation', 'href' => 'https://docs.docker.com/engine/install/#server', 'contrast' => false],
            ['type' => 'text', 'text' => '.'],
        ],
    ],
    'script is dropped' => [
        'Before<script>alert(1)</script>After',
        [['type' => 'text', 'text' => 'BeforeAfter']],
    ],
    'event attribute and unknown tag keep only text' => [
        '<img src="x" onerror="alert(1)"><span onclick="alert(1)" class="text-error">Hi</span> <b>bold</b>',
        [['type' => 'text', 'text' => 'Hi bold']],
    ],
    'javascript link becomes text' => [
        '<a href="javascript:alert(1)">click</a> <a href=" JaVaScRiPt:alert(1)">again</a>',
        [['type' => 'text', 'text' => 'click again']],
    ],
    'non-http link becomes text' => [
        '<a href="data:text/html,x">data</a><a href="/relative">relative</a>',
        [['type' => 'text', 'text' => 'datarelative']],
    ],
    'paragraph and pre blocks' => [
        '<p class="x">One</p><pre>a  b</pre>',
        [
            ['type' => 'block', 'tag' => 'p', 'error' => false, 'children' => [['type' => 'text', 'text' => 'One']]],
            ['type' => 'block', 'tag' => 'pre', 'error' => false, 'children' => [['type' => 'text', 'text' => 'a  b']]],
        ],
    ],
]);
