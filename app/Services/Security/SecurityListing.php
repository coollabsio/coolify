<?php

namespace App\Services\Security;

use App\Enums\SecurityFindingSeverity;
use Illuminate\Support\Collection;

/**
 * The team Security page for one list state: the findings of TeamSecurity with the search and the severity and
 * category filters. The logic of Livewire\Fleet\Security and of its Svelte version (Web\Fleet\SecurityController).
 */
final class SecurityListing
{
    public readonly string $search;

    /** @var list<string> SecurityFindingSeverity values. */
    public readonly array $severities;

    /** @var list<string> Keys of TeamSecurity::CATEGORIES. */
    public readonly array $categories;

    /** @var Collection<int, array<string, mixed>> The findings of the category and search filters. */
    public readonly Collection $inScope;

    /** @var Collection<int, array<string, mixed>> The findings that the table shows, on all its pages. */
    public readonly Collection $shown;

    /**
     * @param  mixed  $severities  Malformed values (a string, nested arrays, unknown values) are dropped.
     */
    public function __construct(public readonly TeamSecurity $security, mixed $search, mixed $severities, mixed $categories)
    {
        $this->search = is_string($search) ? $search : '';
        ['severities' => $this->severities, 'categories' => $this->categories] = self::normalize($severities, $categories);

        // The chips count the findings of the category and search filters, so they say what a click shows.
        $needle = mb_strtolower(trim($this->search));
        $this->inScope = $security->findings
            ->filter(fn (array $finding): bool => ($this->categories === [] || in_array($finding['category'], $this->categories, true))
                && ($needle === '' || str_contains(mb_strtolower($finding['title'].' '.$finding['detail'].' '.$finding['subject']), $needle)))
            ->values();
        $this->shown = $this->severities === []
            ? $this->inScope
            : $this->inScope->filter(fn (array $finding): bool => in_array($finding['severity']->value, $this->severities, true))->values();
    }

    /**
     * Keeps only string values, and only known severities and categories.
     *
     * @return array{severities: list<string>, categories: list<string>}
     */
    public static function normalize(mixed $severities, mixed $categories): array
    {
        $strings = fn (mixed $values): array => array_values(array_unique(array_filter(is_array($values) ? $values : [], 'is_string')));

        return [
            'severities' => array_values(array_intersect($strings($severities), array_column(SecurityFindingSeverity::cases(), 'value'))),
            'categories' => array_values(array_intersect($strings($categories), array_keys(TeamSecurity::CATEGORIES))),
        ];
    }

    /**
     * @return Collection<string, int> Keyed by SecurityFindingSeverity value.
     */
    public function severityCounts(): Collection
    {
        return $this->inScope->countBy(fn (array $finding): string => $finding['severity']->value);
    }

    public function hasFilters(): bool
    {
        return $this->severities !== [] || $this->categories !== [] || trim($this->search) !== '';
    }

    public function hasFindings(): bool
    {
        return $this->security->findings->isNotEmpty();
    }
}
