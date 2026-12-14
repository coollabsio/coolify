<?php

namespace App\Models;

use Illuminate\Database\Eloquent\Factories\HasFactory;

class CloudProviderToken extends BaseModel
{
    use HasFactory;

    protected $fillable = [
        'team_id',
        'provider',
        'token',
        'name',
        'description',
    ];

    protected $hidden = [
        'token',
    ];

    protected $casts = [
        'token' => 'encrypted',
    ];

    public function team()
    {
        return $this->belongsTo(Team::class);
    }

    public function servers()
    {
        return $this->hasMany(Server::class);
    }

    /**
     * Counts the servers that use the token, also the deleted servers whose cloud server delete still waits in the queue.
     */
    public function serverCount(): int
    {
        return $this->servers()->withTrashed()->count();
    }

    public function hasServers(): bool
    {
        return $this->serverCount() > 0;
    }

    public static function ownedByCurrentTeam(array $select = ['*'])
    {
        $selectArray = collect($select)->concat(['id']);

        return self::whereTeamId(currentTeam()->id)->select($selectArray->all());
    }

    public function scopeForProvider($query, string $provider)
    {
        return $query->where('provider', $provider);
    }
}
