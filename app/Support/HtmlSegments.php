<?php

namespace App\Support;

use Dom\Element;
use Dom\HTMLDocument;
use Dom\Node;
use Dom\Text;

/**
 * Turns server HTML that Livewire shows with {!! !!} (`servers.validation_logs`, the errors of
 * RunServerValidationStep, translations such as `repository.url`) into segments that the Svelte UI renders as text,
 * without {@html} (components/ui/HtmlSegments.svelte). Rows from older versions can hold other markup, so only the
 * tags that the writers use become structure: `br`, an `a` with an http(s) link, a `span` with `text-helper`, and a
 * `div`, `p`, or `pre` block (`text-error` marks an error block). Other elements keep only their text; `script`,
 * `style`, and `template` are dropped with their content.
 *
 * @phpstan-type Segment array{type: 'text', text: string}|array{type: 'break'}|array{type: 'link', text: string, href: string, contrast: bool}|array{type: 'highlight', children: list<mixed>}|array{type: 'block', tag: 'div'|'p'|'pre', error: bool, children: list<mixed>}
 */
class HtmlSegments
{
    private const BLOCK_TAGS = ['div', 'p', 'pre'];

    private const DROPPED_TAGS = ['script', 'style', 'template', 'noscript', 'iframe', 'object', 'embed', 'svg', 'math'];

    /**
     * @return list<Segment>
     */
    public static function fromHtml(?string $html): array
    {
        if ($html === null || $html === '') {
            return [];
        }
        $document = HTMLDocument::createFromString('<!DOCTYPE html><html><body>'.$html.'</body></html>', LIBXML_NOERROR, 'UTF-8');

        return self::children($document->body);
    }

    /**
     * @return list<Segment>
     */
    private static function children(Node $parent): array
    {
        $segments = [];
        foreach ($parent->childNodes as $node) {
            array_push($segments, ...self::node($node));
        }

        return self::mergeText($segments);
    }

    /**
     * @return list<Segment>
     */
    private static function node(Node $node): array
    {
        if ($node instanceof Text) {
            return $node->data === '' ? [] : [['type' => 'text', 'text' => $node->data]];
        }
        if (! $node instanceof Element) {
            return [];
        }
        $tag = strtolower($node->localName);
        if (in_array($tag, self::DROPPED_TAGS, true)) {
            return [];
        }
        if ($tag === 'br') {
            return [['type' => 'break']];
        }
        if ($tag === 'a') {
            $href = trim($node->getAttribute('href') ?? '');
            $text = $node->textContent ?? '';
            if (preg_match('#^https?://#i', $href) !== 1) {
                return $text === '' ? [] : [['type' => 'text', 'text' => $text]];
            }

            return [['type' => 'link', 'text' => $text, 'href' => $href, 'contrast' => in_array('text-black', self::classes($node), true)]];
        }
        if ($tag === 'span' && in_array('text-helper', self::classes($node), true)) {
            return [['type' => 'highlight', 'children' => self::children($node)]];
        }
        if (in_array($tag, self::BLOCK_TAGS, true)) {
            return [[
                'type' => 'block',
                'tag' => $tag,
                'error' => in_array('text-error', self::classes($node), true),
                'children' => self::children($node),
            ]];
        }

        return self::children($node);
    }

    /**
     * @return list<string>
     */
    private static function classes(Element $element): array
    {
        return preg_split('/\s+/', trim($element->getAttribute('class') ?? ''), -1, PREG_SPLIT_NO_EMPTY) ?: [];
    }

    /**
     * @param  list<Segment>  $segments
     * @return list<Segment>
     */
    private static function mergeText(array $segments): array
    {
        $merged = [];
        foreach ($segments as $segment) {
            $last = array_key_last($merged);
            if ($segment['type'] === 'text' && $last !== null && $merged[$last]['type'] === 'text') {
                $merged[$last]['text'] .= $segment['text'];

                continue;
            }
            $merged[] = $segment;
        }

        return $merged;
    }
}
