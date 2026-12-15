<?php

namespace App\Enums;

/**
 * The severity of a finding on the team Security page. The cases are in urgency order: the page sorts by it.
 */
enum SecurityFindingSeverity: string
{
    case Critical = 'critical';
    case High = 'high';
    case Medium = 'medium';
    case Low = 'low';

    public function label(): string
    {
        return match ($this) {
            self::Critical => 'Critical',
            self::High => 'High',
            self::Medium => 'Medium',
            self::Low => 'Low',
        };
    }

    /**
     * The type of the shared status badge.
     *
     * @return 'error'|'warning'|'neutral'
     */
    public function badgeType(): string
    {
        return match ($this) {
            self::Critical, self::High => 'error',
            self::Medium => 'warning',
            self::Low => 'neutral',
        };
    }

    /**
     * The severities the dashboard lists under "Needs attention".
     *
     * @return list<self>
     */
    public static function needsAttention(): array
    {
        return [self::Critical, self::High];
    }

    /**
     * The position in the urgency order, 0 first.
     */
    public function order(): int
    {
        return array_search($this, self::cases(), true);
    }
}
