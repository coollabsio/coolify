delete from "environment_variables" where "id" in (
    select "id" from (
        select "id", row_number() over (partition by "resourceable_id" order by "updated_at" desc, "id" desc) as "position" from "environment_variables"
        where "resourceable_type" = 'App\Models\StandaloneRedis' and "key" = 'REDIS_USERNAME'
    ) as "copies" where "position" > 1
);
