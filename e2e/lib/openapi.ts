import fs from 'node:fs';
import { Ajv2020, type ValidateFunction } from 'ajv/dist/2020.js';
import formats from 'ajv-formats';
import YAML from 'yaml';

/**
 * Checks API responses against openapi.yaml (OpenAPI 3.1, so JSON Schema 2020-12).
 *
 * A body that does not match its documented schema is a contract failure.
 * A path, method, or status that the spec does not document is a spec gap. Gaps are reported,
 * and they fail only with OPENAPI_STRICT=1, until the spec is complete.
 */

export type ResponseCheck =
    | { kind: 'valid' }
    | { kind: 'not-api' }
    | { kind: 'gap'; message: string }
    | { kind: 'invalid'; message: string };

type JsonObject = Record<string, unknown>;

/** A body mismatch that is a known spec bug. It is reported as a gap until the spec is fixed. */
export type KnownMismatch = { operation: string; instancePath: string; reason: string };

type Route = {
    template: string;
    pattern: RegExp;
    /** Literal segments win over templated ones, for example `/teams/current` over `/teams/{id}`. */
    literalSegments: number;
};

const API_PREFIX = '/api/v1';
const SPEC_ID = 'openapi.json';
const METHODS = new Set(['get', 'post', 'put', 'patch', 'delete', 'head', 'options']);

/**
 * The spec still uses the OpenAPI 3.0 `nullable` keyword in places. Turn it into the 3.1 form.
 * The author meant "null is allowed", so null also joins an `enum`.
 */
function normalizeNullable(node: unknown): void {
    if (Array.isArray(node)) {
        node.forEach(normalizeNullable);
        return;
    }
    if (node === null || typeof node !== 'object') {
        return;
    }
    const schema = node as JsonObject;
    if (schema.nullable === true) {
        if (typeof schema.type === 'string') {
            schema.type = [schema.type, 'null'];
        } else if (Array.isArray(schema.type) && !schema.type.includes('null')) {
            schema.type = [...schema.type, 'null'];
        }
        if (Array.isArray(schema.enum) && !schema.enum.includes(null)) {
            schema.enum = [...schema.enum, null];
        }
        delete schema.nullable;
    }
    Object.values(schema).forEach(normalizeNullable);
}

const escapePointer = (segment: string) => segment.replace(/~/g, '~0').replace(/\//g, '~1');

export class OpenApiValidator {
    private readonly spec: JsonObject;
    private readonly ajv: Ajv2020;
    private readonly routes: Route[];
    private readonly compiled = new Map<string, ValidateFunction>();

    constructor(
        specPath: string,
        private readonly knownMismatches: KnownMismatch[] = [],
    ) {
        this.spec = YAML.parse(fs.readFileSync(specPath, 'utf8')) as JsonObject;
        normalizeNullable(this.spec);

        // strict: false, because the spec uses OpenAPI-only keywords (`example`) and formats (`int32`, `password`).
        this.ajv = new Ajv2020({ strict: false, allErrors: true });
        formats.default(this.ajv);
        this.ajv.addSchema(this.spec, SPEC_ID);

        this.routes = Object.keys(this.spec.paths as JsonObject)
            .map((template) => ({
                template,
                pattern: new RegExp(`^${template.replace(/[.*+?^$()|[\]\\]/g, '\\$&').replace(/\{[^}]+\}/g, '[^/]+')}$`),
                literalSegments: template.split('/').filter((segment) => segment && !segment.startsWith('{')).length,
            }))
            .sort((a, b) => b.literalSegments - a.literalSegments);
    }

    check(method: string, url: string, status: number, body: unknown): ResponseCheck {
        const { pathname } = new URL(url);
        if (!pathname.startsWith(`${API_PREFIX}/`)) {
            return { kind: 'not-api' };
        }
        const path = pathname.slice(API_PREFIX.length);
        const lowerMethod = method.toLowerCase();
        if (!METHODS.has(lowerMethod)) {
            return { kind: 'gap', message: `unknown method ${method}` };
        }

        const paths = this.spec.paths as Record<string, JsonObject>;
        const route = this.routes.find((candidate) => candidate.pattern.test(path) && paths[candidate.template][lowerMethod]);
        if (!route) {
            return { kind: 'gap', message: `${method} ${path} is not in openapi.yaml` };
        }
        const operation = paths[route.template][lowerMethod] as JsonObject;
        const responses = (operation.responses ?? {}) as JsonObject;
        const statusKey = [String(status), `${String(status)[0]}XX`, 'default'].find((key) => key in responses);
        if (!statusKey) {
            return { kind: 'gap', message: `${method} ${route.template} does not document status ${status}` };
        }

        const pointer = this.schemaPointer(route.template, lowerMethod, statusKey, responses[statusKey] as JsonObject);
        if (pointer === null) {
            return { kind: 'valid' };
        }
        const validate = this.validatorFor(pointer);
        if (validate(body)) {
            return { kind: 'valid' };
        }
        const operationName = `${method.toUpperCase()} ${route.template}`;
        const known = this.knownMismatches.filter((entry) => entry.operation === operationName);
        const unknown = (validate.errors ?? []).filter((error) => !known.some((entry) => new RegExp(entry.instancePath).test(error.instancePath)));
        if (unknown.length === 0) {
            return { kind: 'gap', message: `${operationName} ${status}: known mismatch: ${known.map((entry) => entry.reason).join('; ')}` };
        }
        const errors = unknown.map((error) => `  ${error.instancePath || '/'} ${error.message}`).slice(0, 20);
        return { kind: 'invalid', message: `${operationName} ${status} does not match the schema:\n${errors.join('\n')}` };
    }

    /** A JSON pointer to the JSON schema of the response, or null when the response has no JSON body. */
    private schemaPointer(template: string, method: string, statusKey: string, response: JsonObject): string | null {
        let pointer = `#/paths/${escapePointer(template)}/${method}/responses/${statusKey}`;
        if (typeof response.$ref === 'string') {
            pointer = response.$ref;
            response = this.resolve(response.$ref);
        }
        const content = response.content as Record<string, JsonObject> | undefined;
        if (!content?.['application/json']?.schema) {
            return null;
        }
        return `${pointer}/content/${escapePointer('application/json')}/schema`;
    }

    private resolve(ref: string): JsonObject {
        return ref
            .replace(/^#\//, '')
            .split('/')
            .reduce<unknown>((node, segment) => (node as JsonObject)[segment.replace(/~1/g, '/').replace(/~0/g, '~')], this.spec) as JsonObject;
    }

    private validatorFor(pointer: string): ValidateFunction {
        let validate = this.compiled.get(pointer);
        if (!validate) {
            validate = this.ajv.compile({ $ref: `${SPEC_ID}${pointer}` });
            this.compiled.set(pointer, validate);
        }
        return validate;
    }
}
