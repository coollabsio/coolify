<?php

use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

uses(RefreshDatabase::class);

/*
 * Guard: every boolean column of a model table reads as a PHP bool on every database.
 * Without a `boolean` cast, SQLite returns 0/1 and PostgreSQL returns true/false, so a strict
 * `=== false` check passes in the SQLite tests and behaves differently in production.
 * Only PostgreSQL keeps the column type (the SQLite test schema stores booleans as INTEGER),
 * so the guard runs in the PostgreSQL lane (phpunit.pgsql.xml).
 */
it('casts every boolean column of a model to bool', function () {
    /** @var array<string, list<Model>> $modelsByTable */
    $modelsByTable = [];
    $files = new RecursiveIteratorIterator(new RecursiveDirectoryIterator(app_path('Models'), FilesystemIterator::SKIP_DOTS));
    foreach ($files as $file) {
        $class = 'App\\Models\\'.str_replace(['/', '.php'], ['\\', ''], substr($file->getPathname(), strlen(app_path('Models')) + 1));
        if (! class_exists($class) || ! is_subclass_of($class, Model::class) || (new ReflectionClass($class))->isAbstract()) {
            continue;
        }
        $model = new $class;
        $modelsByTable[$model->getTable()][] = $model;
    }

    $missing = [];
    foreach ($modelsByTable as $table => $models) {
        foreach (Schema::getColumns($table) as $column) {
            if ($column['type_name'] !== 'bool') {
                continue;
            }
            $isCast = collect($models)->contains(fn (Model $model) => $model->hasCast($column['name'], ['bool', 'boolean']));
            if (! $isCast) {
                $missing[] = $table.'.'.$column['name'].' ('.collect($models)->map(fn (Model $model) => $model::class)->implode(', ').')';
            }
        }
    }

    sort($missing);
    expect($missing)->toBe([], 'Add a `boolean` cast for these columns');
})->skip(fn () => DB::connection()->getDriverName() !== 'pgsql', 'SQLite has no boolean column type; runs with phpunit.pgsql.xml');
