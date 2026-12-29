// scripts/skills/skill-config-schema/schema.mjs — the JSON Schema for .boss-skills.json.
//
// The single source of the HARD (throwing) constraints skills-toolbox/skill-config.mjs
// validateConfig enforces. build.mjs compiles it with ajv into a dependency-free standalone module
// (skills-toolbox/skill-config-validate.generated.mjs) that the vendored toolboxes import. Soft
// constraints — a value that warns and falls back to a default — stay in validateConfig, so a
// value with a soft rule is declared here as a known key with no constraint.
//
// Two annotation keywords carry what JSON Schema cannot:
//   - `x-msg`: the operator-facing message for a failure under this node. A string covers every
//     failure at this node and below it (unless a deeper node has its own); an object maps an ajv
//     keyword to a message for failures of that keyword directly on this node. A missing required
//     property is reported as a `type` failure of that property's own schema. Placeholders:
//     `{N}` instance path segment N, `{json}` the JSON of the value this node validates, `{.k}`
//     that value's property k, `{extra}` the unknown key or property name.
//   - `x-unknown: 'warn'`: an unknown key in this closed object warns and is ignored instead of
//     failing. Without it, `additionalProperties: false` fails like any other constraint.

export const VERIFY_PATH_LABEL_MAX = 60
export const ADAPTER_KINDS = ['tracker', 'publish', 'sessionRunner']
export const PLAN_SECTION_REQUIRED_KINDS = ['always', 'needs-human', 'open-questions', 'optional']
export const VERIFY_HUMAN_REVIEW_CATEGORIES = ['database', 'security', 'ui']
export const MODEL_ROLES = [
  'planDrafter',
  'buildImplementer',
  'buildImplementerHard',
  'reviewMember',
  'reviewCorrectness',
  'reviewSecurity',
  'reviewGuidelines',
  'reviewVerifier',
  'reviewSecondModel',
  'verifyJudge',
  'verifyResolution',
  'verifyIntent',
  'verifyProofAuthor',
  'verifyExtension',
  'verifySecondJudge',
  'epicChild',
]

const nonEmptyString = { type: 'string', minLength: 1 }
const textOf = (maxLength) => ({ ...nonEmptyString, maxLength })
const has = (key) => ({ properties: { [key]: true }, required: [key] })
// A string with at least one non-whitespace character (JS `s.trim() !== ''`).
const nonBlankString = { type: 'string', pattern: '\\S' }
// One line with at least one non-whitespace character. The leading class excludes \S so the
// pattern stays linear; overlapping `[^\r\n]*\S` backtracks quadratically on long strings.
const singleLine = { type: 'string', pattern: '^[^\\S\\r\\n]*\\S[^\\r\\n]*$' }
// A GitHub login, or an org/team slug: the reviewers verify asks to review a park.
const REVIEWER = '^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?(?:/[A-Za-z0-9._-]+)?$'
/** @template T @param {T} extra */
const object = (extra = /** @type {T} */ ({})) => ({ type: 'object', ...extra })
const known = {}

const GLOB_LIST_SHAPE = `an array of non-empty glob strings or {glob, label} objects (label: one line, at most ${VERIFY_PATH_LABEL_MAX} chars)`
const globList = (msg) => ({
  type: 'array',
  'x-msg': msg,
  items: {
    anyOf: [
      nonEmptyString,
      object({
        required: ['glob'],
        properties: {
          glob: nonEmptyString,
          label: { ...singleLine, maxLength: VERIFY_PATH_LABEL_MAX },
        },
        additionalProperties: false,
      }),
    ],
  },
})

const safeInteger = (minimum) => ({
  type: 'integer',
  minimum,
  maximum: Number.MAX_SAFE_INTEGER,
  'x-msg': 'retro.{1} must be a valid integer',
})

const retro = object({
  'x-msg': { type: 'retro must be an object', additionalProperties: 'retro.{extra} is unknown' },
  properties: {
    maxIssues: safeInteger(0),
    staleDays: safeInteger(0),
    minRuns: safeInteger(1),
    gateThreshold: safeInteger(1),
    pathAliases: object({
      'x-msg': 'retro.pathAliases must map non-empty strings',
      propertyNames: nonBlankString,
      additionalProperties: nonBlankString,
    }),
    guidanceAudit: object({ 'x-msg': 'retro.guidanceAudit must be an object' }),
    upstream: object({
      'x-msg': 'retro.upstream must be either {notesRepo: non-blank string} or {self: true}',
      oneOf: [
        object({
          required: ['notesRepo'],
          properties: { notesRepo: nonBlankString },
          additionalProperties: false,
        }),
        object({
          required: ['self'],
          properties: { self: { const: true } },
          additionalProperties: false,
        }),
      ],
    }),
  },
  additionalProperties: false,
})

// Which ticketless PRs verify admits, by author class. Closed at every level, so a typo fails rather
// than silently admitting nothing, and `fork` takes no `merge`: a fork PR never merges on pass.
const admitClass = (name, merge) =>
  object({
    'x-msg': {
      type: `verifyDefaults.admission.${name} must be an object when present`,
      additionalProperties: `verifyDefaults.admission.${name}.{extra} is unknown (expected ${merge ? 'admit, merge' : 'admit'})`,
    },
    properties: {
      admit: {
        type: 'boolean',
        'x-msg': `verifyDefaults.admission.${name}.admit must be a boolean when present`,
      },
      ...(merge && {
        merge: {
          enum: ['human', 'auto'],
          'x-msg': `verifyDefaults.admission.${name}.merge must be "human" or "auto" when present`,
        },
      }),
    },
    additionalProperties: false,
  })
const VERIFY_ADMISSION_LABEL_ROLES = ['optIn', 'optOut', 'mergeOnPass', 'repair']
const admission = object({
  'x-msg': {
    type: 'verifyDefaults.admission must be an object when present',
    additionalProperties:
      'verifyDefaults.admission.{extra} is unknown (expected human, bot, fork, labels)',
  },
  properties: {
    human: admitClass('human', true),
    bot: admitClass('bot', true),
    fork: admitClass('fork', false),
    labels: object({
      'x-msg': {
        type: 'verifyDefaults.admission.labels must be an object when present',
        additionalProperties: `verifyDefaults.admission.labels.{extra} is unknown (expected ${VERIFY_ADMISSION_LABEL_ROLES.join(', ')})`,
      },
      properties: Object.fromEntries(
        VERIFY_ADMISSION_LABEL_ROLES.map((role) => [
          role,
          {
            ...singleLine,
            'x-msg': `verifyDefaults.admission.labels.${role} must be a non-empty, single-line label name when present`,
          },
        ]),
      ),
      additionalProperties: false,
    }),
  },
  additionalProperties: false,
})

// The built-in verify areas that can raise an ask (AREAS in skills-toolbox/verify/verify-areas.mjs,
// less housekeeping and other), then the humanReview categories. A test derives the same set.
export const VERIFY_MERGE_AREAS = [
  'migrations',
  'api-contract',
  'infra',
  'agent-rules',
  'dependencies',
  'ui',
  'database',
  'security',
]
const MERGE_RULE_KEYS = ['level', 'area', 'proof', 'change', 'paths', 'name', 'since']
const merge = object({
  'x-msg': {
    type: 'verifyDefaults.merge must be an object when present',
    additionalProperties: 'verifyDefaults.merge.{extra} is unknown (expected policy, auto)',
  },
  properties: {
    policy: {
      type: 'string',
      minLength: 1,
      maxLength: 200,
      pattern: '^(?!/)(?![A-Za-z]:)(?!.*[\\\\\\u0000])(?!(?:.*/)?\\.\\.?(/|$)).*\\.md$',
      'x-msg':
        'verifyDefaults.merge.policy must be a repo-relative Markdown (.md) path when present',
    },
    auto: {
      type: 'array',
      maxItems: 32,
      'x-msg': {
        type: 'verifyDefaults.merge.auto must be an array of rules',
        maxItems: 'verifyDefaults.merge.auto holds at most 32 rules',
      },
      items: object({
        'x-msg': {
          type: 'verifyDefaults.merge.auto.{3} must be an object',
          additionalProperties: `verifyDefaults.merge.auto.{3}.{extra} is unknown (expected ${MERGE_RULE_KEYS.join(', ')})`,
        },
        properties: {
          level: {
            enum: ['high', 'moderate', 'low'],
            'x-msg': 'verifyDefaults.merge.auto.{3}.level must be "high", "moderate" or "low"',
          },
          area: {
            enum: VERIFY_MERGE_AREAS,
            'x-msg': `verifyDefaults.merge.auto.{3}.area must be one of ${VERIFY_MERGE_AREAS.join(', ')}`,
          },
          proof: {
            enum: ['tests', 'recording'],
            'x-msg': 'verifyDefaults.merge.auto.{3}.proof must be "tests" or "recording"',
          },
          change: {
            enum: ['additive'],
            'x-msg': 'verifyDefaults.merge.auto.{3}.change must be "additive"',
          },
          paths: {
            type: 'array',
            minItems: 1,
            maxItems: 32,
            items: textOf(200),
            'x-msg': 'verifyDefaults.merge.auto.{3}.paths must be a list of 1 to 32 path globs',
          },
          name: {
            ...textOf(80),
            'x-msg': 'verifyDefaults.merge.auto.{3}.name must be a text of at most 80 characters',
          },
          since: {
            type: 'string',
            pattern: '^\\d{4}-(0[1-9]|1[0-2])-(0[1-9]|[12]\\d|3[01])$',
            'x-msg': 'verifyDefaults.merge.auto.{3}.since must be a day like 2026-12-29',
          },
        },
        additionalProperties: false,
        allOf: [
          {
            if: has('proof'),
            then: { required: ['area'], properties: { area: { const: 'ui' } } },
            'x-msg': 'verifyDefaults.merge.auto.{3}.proof needs area "ui"',
          },
          {
            if: has('change'),
            then: has('area'),
            'x-msg': 'verifyDefaults.merge.auto.{3}.change needs an area',
          },
          {
            anyOf: [has('level'), has('area')],
            'x-msg': 'verifyDefaults.merge.auto.{3} must name a level or an area',
          },
        ],
      }),
    },
  },
  additionalProperties: false,
})

const proofDefaults = object({
  'x-msg': 'proofDefaults must be an object when present',
  'x-unknown': 'warn',
  additionalProperties: false,
  properties: {
    pages: {
      enum: ['all', 'parked', 'none'],
      'x-msg': 'proofDefaults.pages must be "all", "parked" or "none" when present',
    },
    author: {
      enum: ['all', 'parked', 'none'],
      'x-msg': 'proofDefaults.author must be "all", "parked" or "none" when present',
    },
    builtins: object({
      'x-msg': 'proofDefaults.builtins must be an object when present',
      'x-unknown': 'warn',
      additionalProperties: false,
      patternProperties: {
        '^boss-verify-[a-z0-9][a-z0-9-]*$': {
          type: 'boolean',
          'x-msg': 'proofDefaults.builtins.{2} must be true or false',
        },
      },
    }),
    sections: object({
      'x-msg': 'proofDefaults.sections must be an object when present',
      'x-unknown': 'warn',
      additionalProperties: false,
      patternProperties: {
        '^[a-z][a-z0-9-]{1,23}$': {
          type: 'boolean',
          'x-msg': 'proofDefaults.sections.{2} must be true or false',
        },
      },
    }),
    dbt: object({
      'x-msg': 'proofDefaults.dbt must be an object when present',
      'x-unknown': 'warn',
      additionalProperties: false,
      properties: {
        piiTerms: {
          type: 'array',
          items: nonBlankString,
          'x-msg': 'proofDefaults.dbt.piiTerms must be an array of non-blank strings',
        },
      },
    }),
    media: object({
      'x-msg': 'proofDefaults.media must be an object when present',
      'x-unknown': 'warn',
      additionalProperties: false,
      properties: {
        sources: {
          type: 'array',
          maxItems: 8,
          items: object({
            additionalProperties: false,
            'x-unknown': 'warn',
            'x-msg': 'proofDefaults.media.sources.{3} must be an object',
            required: ['suite', 'workflow', 'job', 'artifact'],
            properties: {
              suite: {
                type: 'string',
                pattern: '^[a-z][a-z0-9-]{0,23}$',
                'x-msg':
                  'proofDefaults.media.sources.{3}.suite must be a lower-case suite name of at most 24 characters',
              },
              workflow: {
                type: 'string',
                pattern: '^[A-Za-z0-9._-]+\\.ya?ml$',
                'x-msg':
                  'proofDefaults.media.sources.{3}.workflow must be a YAML workflow file name',
              },
              job: {
                ...nonBlankString,
                'x-msg': 'proofDefaults.media.sources.{3}.job must be a non-blank string',
              },
              artifact: {
                type: 'string',
                pattern: '\\{head\\}',
                'x-msg': 'proofDefaults.media.sources.{3}.artifact must contain {head}',
              },
            },
          }),
          'x-msg': 'proofDefaults.media.sources must be an array of at most 8 sources',
        },
      },
    }),
    fallback: {
      enum: ['check-run', 'none'],
      'x-msg': 'proofDefaults.fallback must be "check-run" or "none" when present',
    },
  },
})

const verifyDefaults = object({
  'x-msg': { type: 'verifyDefaults must be an object when present' },
  // Open on purpose: an older tree ignores a knob a newer one added.
  properties: {
    alwaysReview: object({
      'x-msg': {
        type: 'verifyDefaults.alwaysReview must be an object mapping area names to glob arrays',
      },
      propertyNames: {
        ...singleLine,
        maxLength: VERIFY_PATH_LABEL_MAX,
        'x-msg': `verifyDefaults.alwaysReview area names must be non-blank, single-line names of at most ${VERIFY_PATH_LABEL_MAX} characters`,
      },
      additionalProperties: {
        type: 'array',
        items: nonEmptyString,
        'x-msg': 'verifyDefaults.alwaysReview.{2} must be an array of non-empty glob strings',
      },
    }),
    noSignOff: {
      type: 'array',
      items: nonEmptyString,
      'x-msg': 'verifyDefaults.noSignOff must be an array of non-empty glob strings',
    },
    neverReview: {
      type: 'array',
      items: nonEmptyString,
      'x-msg':
        'verifyDefaults.neverReview (the deprecated alias of noSignOff) must be an array of non-empty glob strings',
    },
    alwaysHumanPaths: globList(`verifyDefaults.alwaysHumanPaths must be ${GLOB_LIST_SHAPE}`),
    requireGreenBase: {
      type: 'boolean',
      'x-msg': 'verifyDefaults.requireGreenBase must be a boolean when present',
    },
    // A head no CI reported on (skills-toolbox/verify/verify-ci-absent.mjs).
    ci: object({
      'x-msg': {
        type: 'verifyDefaults.ci must be an object when present',
        additionalProperties:
          'verifyDefaults.ci.{extra} is unknown (expected whenAbsent, absentGraceMinutes)',
      },
      properties: {
        whenAbsent: {
          enum: ['wait', 'park'],
          'x-msg': 'verifyDefaults.ci.whenAbsent must be "wait" or "park" when present',
        },
        absentGraceMinutes: {
          type: 'integer',
          minimum: 0,
          maximum: 10080,
          'x-msg':
            'verifyDefaults.ci.absentGraceMinutes must be a whole number of minutes from 0 to 10080 when present',
        },
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    secondJudge: object({
      'x-msg': {
        type: 'verifyDefaults.secondJudge must be an object when present',
        additionalProperties: 'verifyDefaults.secondJudge.{extra} is unknown (expected asks)',
      },
      properties: {
        asks: {
          type: 'array',
          maxItems: 16,
          'x-msg': {
            type: 'verifyDefaults.secondJudge.asks must be an array of non-blank, single-line ask ids',
            maxItems: 'verifyDefaults.secondJudge.asks holds at most 16 ask ids',
          },
          items: {
            ...singleLine,
            'x-msg': 'verifyDefaults.secondJudge.asks.{3} must be a non-blank, single-line ask id',
          },
        },
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    generatedPaths: globList(`verifyDefaults.generatedPaths must be ${GLOB_LIST_SHAPE}`),
    generatedChecks: {
      type: 'array',
      items: singleLine,
      'x-msg':
        'verifyDefaults.generatedChecks must be an array of non-empty, single-line check names',
    },
    reviewers: {
      type: 'array',
      items: { type: 'string', pattern: REVIEWER },
      'x-msg': 'verifyDefaults.reviewers must be an array of GitHub logins or org/team slugs',
    },
    humanReview: object({
      'x-msg': {
        type: 'verifyDefaults.humanReview must be an object when present',
        additionalProperties: `verifyDefaults.humanReview.{extra} is unknown (expected ${VERIFY_HUMAN_REVIEW_CATEGORIES.join(', ')})`,
      },
      properties: Object.fromEntries(
        VERIFY_HUMAN_REVIEW_CATEGORIES.map((category) => [
          category,
          globList(`verifyDefaults.humanReview.${category} must be ${GLOB_LIST_SHAPE}`),
        ]),
      ),
      additionalProperties: false,
    }),
    admission,
    merge,
  },
  allOf: [
    {
      not: {
        properties: { noSignOff: true, neverReview: true },
        required: ['noSignOff', 'neverReview'],
      },
      'x-msg':
        'verifyDefaults.noSignOff and verifyDefaults.neverReview cannot both be set: neverReview is the deprecated alias of noSignOff',
    },
  ],
})

const roleMap = (field) =>
  object({
    'x-msg': { type: `trackerConfig.{1}.${field} must be an object when present` },
    additionalProperties: {
      ...nonEmptyString,
      'x-msg': `trackerConfig.{1}.${field}.{3} must be a non-empty string`,
    },
  })

const trackerAdapter = object({
  'x-msg': { type: 'trackerConfig.{1} must be an object' },
  required: ['mcpServer'],
  // Open: adapter-specific identity keys a newer core reads must not fail an older copy.
  properties: {
    mcpServer: {
      ...nonEmptyString,
      'x-msg': 'trackerConfig.{1}.mcpServer must be a non-empty string',
    },
    ...Object.fromEntries(
      ['team', 'teamKey', 'workspace'].map((field) => [
        field,
        {
          ...nonEmptyString,
          'x-msg': `trackerConfig.{1}.${field} must be a non-empty string when present`,
        },
      ]),
    ),
    apiUrl: {
      type: 'string',
      pattern: '^https://[^\\s/]\\S*$',
      'x-msg': 'trackerConfig.{1}.apiUrl must be an https URL when present',
    },
    states: roleMap('states'),
    labels: roleMap('labels'),
    githubLabels: roleMap('githubLabels'),
    descriptionNormalization: object({
      'x-msg': {
        type: 'trackerConfig.{1}.descriptionNormalization must be an object when present',
      },
      properties: {
        tolerated: {
          type: 'array',
          'x-msg':
            'trackerConfig.{1}.descriptionNormalization.tolerated must be an array of transform ids',
          items: {
            ...nonEmptyString,
            'x-msg':
              'trackerConfig.{1}.descriptionNormalization.tolerated entries must be non-empty strings; got {json}',
          },
        },
        onUnattributedDrift: {
          ...nonEmptyString,
          'x-msg':
            'trackerConfig.{1}.descriptionNormalization.onUnattributedDrift must be a non-empty string; got {json}',
        },
      },
    }),
    followUpLabels: {
      type: 'array',
      minItems: 1,
      items: nonEmptyString,
      'x-msg': 'trackerConfig.{1}.followUpLabels must be a non-empty array of non-empty strings',
    },
    // Owned by skills-toolbox/selection.mjs validateSelectionBlock, which validateConfig still calls.
    selection: known,
  },
})

const trackerTeamField = (field, rule, node) => ({
  ...node,
  'x-msg': `trackerConfig.{1}.teams[{3}].${field} ${rule}`,
})
const trackerTeamRoleMap = (field) =>
  object({
    'x-msg': `trackerConfig.{1}.teams[{3}].${field} must map roles to non-empty strings when present`,
    additionalProperties: nonEmptyString,
  })
const linearAdapter = {
  ...trackerAdapter,
  properties: {
    ...trackerAdapter.properties,
    teams: {
      type: 'array',
      minItems: 1,
      'x-msg': {
        type: 'trackerConfig.{1}.teams must be a non-empty array',
        minItems: 'trackerConfig.{1}.teams must be a non-empty array',
      },
      items: object({
        'x-msg': {
          type: 'trackerConfig.{1}.teams[{3}] must be an object',
          additionalProperties:
            'trackerConfig.{1}.teams[{3}].{extra} is unknown (expected team, teamKey, apiKeyEnv, paths, states, labels, mcpServer)',
        },
        required: ['team', 'teamKey', 'apiKeyEnv'],
        properties: {
          team: trackerTeamField('team', 'must be a non-empty string', nonBlankString),
          teamKey: trackerTeamField(
            'teamKey',
            'must be the ticket prefix: letters, digits and underscores',
            { type: 'string', pattern: '^[A-Za-z0-9_]+$' },
          ),
          apiKeyEnv: trackerTeamField(
            'apiKeyEnv',
            'must be the NAME of an environment variable such as LINEAR_API_KEY or ACME_LINEAR_API_KEY (at most 64 characters), never the key itself',
            {
              type: 'string',
              maxLength: 64,
              pattern: '^([A-Z][A-Z0-9_]*_)?LINEAR_API_KEY(_[A-Z0-9_]+)?$',
            },
          ),
          paths: trackerTeamField('paths', 'must be an array of non-empty repository folders', {
            type: 'array',
            items: nonBlankString,
          }),
          states: trackerTeamRoleMap('states'),
          labels: trackerTeamRoleMap('labels'),
          mcpServer: trackerTeamField(
            'mcpServer',
            'must be a non-empty string when present',
            nonEmptyString,
          ),
        },
        additionalProperties: false,
      }),
    },
  },
}

const publishAdapter = object({
  'x-msg': { type: 'publishConfig.{1} must be an object' },
  required: ['baseUrl'],
  properties: {
    kind: {
      enum: ['daemon', 'access-put'],
      'x-msg': 'publishConfig.{1}.kind must be "daemon" or "access-put"',
    },
    keychainService: {
      ...nonEmptyString,
      'x-msg': 'publishConfig.{1}.keychainService must be a non-empty string',
    },
    bucket: { ...nonEmptyString, 'x-msg': 'publishConfig.{1}.bucket must be a non-empty string' },
    baseUrl: { ...nonEmptyString, 'x-msg': 'publishConfig.{1}.baseUrl must be a non-empty string' },
  },
  allOf: [
    {
      if: { not: { properties: { kind: { const: 'access-put' } }, required: ['kind'] } },
      then: { required: ['bucket'], properties: { bucket: true } },
      'x-msg': 'publishConfig.{1}.bucket must be a non-empty string',
    },
  ],
})

// `publishConfig.proof: false` opts out of the hosted proof fallback. A non-object fails only the
// `type` or `not` keyword here, since publishAdapter's object rules ignore non-objects, so a
// malformed object keeps its specific message instead of collapsing into an anyOf.
const PROOF_SHAPE = 'publishConfig.proof must be an object or false'
// A block holding only `hostedFallback` names no publisher (a hook repo's opt-out), so it needs
// neither baseUrl nor bucket. Any other block keeps the publisher requirements.
const FALLBACK_ONLY = {
  required: ['hostedFallback'],
  properties: { hostedFallback: true },
  maxProperties: 1,
}
const { required: _publisherRequired, ...publishShape } = publishAdapter
const proofPublishAdapter = {
  ...publishShape,
  allOf: [
    {
      if: { not: FALLBACK_ONLY },
      then: { required: ['baseUrl'], properties: { baseUrl: true } },
      'x-msg': 'publishConfig.proof.baseUrl must be a non-empty string',
    },
    {
      if: {
        not: {
          anyOf: [
            { properties: { kind: { const: 'access-put' } }, required: ['kind'] },
            FALLBACK_ONLY,
          ],
        },
      },
      then: { required: ['bucket'], properties: { bucket: true } },
      'x-msg': 'publishConfig.proof.bucket must be a non-empty string',
    },
  ],
  properties: {
    ...publishAdapter.properties,
    hostedFallback: {
      type: 'boolean',
      'x-msg': 'publishConfig.proof.hostedFallback must be a boolean',
    },
  },
  type: ['object', 'boolean'],
  not: { const: true, 'x-msg': PROOF_SHAPE },
  'x-msg': { type: PROOF_SHAPE },
}

const planDependencyList = (key) => ({
  type: 'array',
  'x-msg': `planDependencies.${key} must be an array`,
  items: {
    ...nonEmptyString,
    'x-msg': `planDependencies.${key} entries must be non-empty strings`,
  },
})

const AREA_ALIAS_MSG =
  'planDependencies.areaAliases.{extra} must map to a non-empty string or an array of them'

const planDependencies = object({
  'x-msg': {
    type: 'planDependencies must be an object',
    additionalProperties: 'planDependencies.{extra} is not a known key',
  },
  properties: {
    moduleRoots: planDependencyList('moduleRoots'),
    repoWideTokens: planDependencyList('repoWideTokens'),
    areaAliases: object({
      'x-msg': { type: 'planDependencies.areaAliases must be an object' },
      propertyNames: { minLength: 1, 'x-msg': AREA_ALIAS_MSG },
      additionalProperties: {
        'x-msg':
          'planDependencies.areaAliases.{2} must map to a non-empty string or an array of them',
        anyOf: [nonEmptyString, { type: 'array', items: nonEmptyString }],
      },
    }),
  },
  additionalProperties: false,
})

const planContract = object({
  'x-msg': { type: 'planContract must be an object' },
  required: ['version', 'sections'],
  properties: {
    version: {
      type: 'integer',
      minimum: 1,
      'x-msg': 'planContract.version must be a positive integer',
    },
    sections: {
      type: 'array',
      minItems: 1,
      'x-msg': {
        type: 'planContract.sections must be a non-empty array',
        minItems: 'planContract.sections must be a non-empty array',
      },
      items: object({
        'x-msg': { type: 'planContract.sections entries must be objects' },
        allOf: [
          {
            'x-msg': 'planContract.sections entry {json} needs a non-empty string heading',
            required: ['heading'],
            properties: { heading: nonEmptyString },
          },
          {
            'x-msg': `planContract.sections entry "{.heading}" required must be one of ${PLAN_SECTION_REQUIRED_KINDS.join(', ')}`,
            required: ['required'],
            properties: { required: { enum: PLAN_SECTION_REQUIRED_KINDS } },
          },
        ],
      }),
    },
  },
  additionalProperties: false,
  'x-unknown': 'warn',
})

/** Top-level keys in the order validateConfig reports them; the first failing key wins. */
export const schema = object({
  required: [
    'env',
    'adapters',
    'extensionRoots',
    'trackerConfig',
    'publishConfig',
    'planStorage',
    'planContract',
  ],
  properties: {
    retro,
    // Retired review machinery: accepted here, then warned about and dropped by validateConfig.
    lensMap: known,
    reviewLedger: known,
    // Retired merge-consent block (docs/skills/skill-config.md): still accepted, silently ignored.
    completionDefaults: known,
    reviewDefaults: object({
      'x-msg': { type: 'reviewDefaults must be an object when present' },
      properties: {
        softBudgetMinutes: known,
        hangGuardMinutes: known,
        rounds: known,
        deltaFileThreshold: known,
        maxDispatchedRounds: known,
        forceFull: known,
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    // A malformed `review` warns and falls back to the default review, so it has no `type`; the
    // key list still applies whenever it is an object.
    review: {
      properties: { secondModel: known, skill: known },
      additionalProperties: false,
      'x-unknown': 'warn',
    },
    // A malformed role value warns and is ignored by skills-toolbox/skill-models.mjs, which owns
    // the value shape; this node only names the roles, so an unknown one warns.
    models: {
      properties: Object.fromEntries(MODEL_ROLES.map((role) => [role, known])),
      additionalProperties: false,
      'x-unknown': 'warn',
    },
    // A malformed list warns and falls back to the default roles in skills-toolbox/skill-models.mjs,
    // which owns the value shape (an array of MODEL_ROLES names).
    subagentPoolRoles: known,
    buildDefaults: object({
      'x-msg': { type: 'buildDefaults must be an object when present' },
      properties: {
        verifyFastPath: {
          type: 'boolean',
          'x-msg': 'buildDefaults.verifyFastPath must be a boolean when present',
        },
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    epicDefaults: object({
      'x-msg': { type: 'epicDefaults must be an object when present' },
      properties: { childWallClockMinutes: known },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    notesDefaults: object({
      'x-msg': { type: 'notesDefaults must be an object when present' },
      properties: { sampleRate: known },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    verifyDefaults,
    proofDefaults,
    commands: object({
      'x-msg': { type: 'commands must be an object when present' },
      additionalProperties: {
        ...nonEmptyString,
        'x-msg': 'commands.{1} must be a non-empty string',
      },
    }),
    // Evidence boss-build's acceptance certification may use besides a criterion's own command
    // (skills-toolbox/build/acceptance-evidence.mjs).
    acceptance: object({
      'x-msg': { type: 'acceptance must be an object when present' },
      properties: {
        derivedChecks: {
          type: 'array',
          'x-msg':
            'acceptance.derivedChecks must be an array of {glob, command} objects whose command contains {file} or {files}',
          items: object({
            required: ['glob', 'command'],
            properties: {
              glob: nonBlankString,
              command: { type: 'string', pattern: '\\{files?\\}' },
            },
            additionalProperties: false,
          }),
        },
        fullGateCommands: {
          type: 'array',
          items: {
            anyOf: [
              nonBlankString,
              object({
                required: ['dir', 'command'],
                properties: { dir: nonBlankString, command: nonBlankString },
                additionalProperties: false,
              }),
            ],
          },
          'x-msg':
            'acceptance.fullGateCommands must be an array of non-empty command strings or {dir, command} objects',
        },
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    test: object({
      'x-msg': { type: 'test must be an object when present' },
      properties: {
        manifestPath: {
          ...nonEmptyString,
          'x-msg': 'test.manifestPath must be a non-empty string when present',
        },
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    env: object({
      'x-msg': { type: 'env.headlessSignals must be an array' },
      required: ['headlessSignals', 'headlessWhenNoTty'],
      properties: {
        headlessSignals: {
          type: 'array',
          'x-msg': { type: 'env.headlessSignals must be an array' },
          items: object({
            'x-msg': { type: 'env.headlessSignals entries must be objects' },
            allOf: [
              {
                'x-msg': 'env.headlessSignals entry {json} needs a non-empty string var',
                required: ['var'],
                properties: { var: nonEmptyString },
              },
              {
                'x-msg': 'env.headlessSignals entry "{.var}" needs present:true or a string equals',
                anyOf: [
                  { required: ['present'], properties: { present: { const: true } } },
                  { required: ['equals'], properties: { equals: { type: 'string' } } },
                ],
              },
            ],
          }),
        },
        headlessWhenNoTty: { type: 'boolean', 'x-msg': 'env.headlessWhenNoTty must be a boolean' },
      },
    }),
    adapters: object({
      'x-msg': { type: 'adapters must be an object' },
      required: ADAPTER_KINDS,
      properties: Object.fromEntries(
        ADAPTER_KINDS.map((kind) => [
          kind,
          { ...nonEmptyString, 'x-msg': `adapters.${kind} must be a non-empty string` },
        ]),
      ),
    }),
    extensionRoots: {
      type: 'array',
      minItems: 1,
      items: nonEmptyString,
      'x-msg': 'extensionRoots must be a non-empty array of non-empty strings',
    },
    trackerConfig: object({
      'x-msg': { type: 'trackerConfig must be an object' },
      properties: {
        linear: linearAdapter,
        github: {
          ...trackerAdapter,
          required: ['repository'],
          properties: {
            ...trackerAdapter.properties,
            repository: {
              type: 'string',
              pattern: '^(?:[A-Za-z0-9.-]+/)?[A-Za-z0-9-]+/[A-Za-z0-9._-]+$',
            },
          },
        },
      },
      additionalProperties: trackerAdapter,
    }),
    publishConfig: object({
      'x-msg': { type: 'publishConfig must be an object' },
      properties: { proof: proofPublishAdapter },
      additionalProperties: publishAdapter,
    }),
    planStorage: object({
      'x-msg': { type: 'planStorage must be an object' },
      required: ['kind'],
      properties: {
        // "r2" is deprecated: validateConfig warns and rewrites it.
        kind: {
          enum: ['tracker-attachment', 'r2'],
          'x-msg': 'planStorage.kind must be "tracker-attachment"',
        },
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    planDependencies,
    planContract,
    // Check names a PR head must have run before it is green (skills-toolbox/ci/required-checks.mjs).
    ci: object({
      'x-msg': { type: 'ci must be an object when present' },
      properties: {
        request: object({
          'x-msg':
            'ci.request must be an object with workflows containing workflow file names (.yml or .yaml)',
          properties: {
            workflows: {
              type: 'array',
              items: { type: 'string', pattern: '^[A-Za-z0-9._-]+\\.ya?ml$' },
            },
            coverageJobs: object({
              additionalProperties: {
                type: 'array',
                minItems: 1,
                items: nonBlankString,
              },
            }),
          },
          additionalProperties: false,
        }),
        dependabot: object({
          properties: {
            required: {
              type: 'array',
              items: object({
                required: ['name'],
                properties: {
                  name: nonBlankString,
                  paths: { type: 'array', items: { ...nonBlankString, not: { pattern: '^!' } } },
                },
                additionalProperties: false,
              }),
            },
          },
          additionalProperties: false,
        }),
        required: object({
          'x-msg':
            'ci.required must be an object of checks (non-empty check names) and optional exemptBases (non-empty base branches)',
          properties: {
            checks: { type: 'array', items: nonBlankString },
            exemptBases: { type: 'array', items: nonBlankString },
          },
          additionalProperties: false,
        }),
      },
      additionalProperties: false,
      'x-unknown': 'warn',
    }),
    // Read by other toolbox modules, not validated here.
    gateCache: known,
    builtinExtensions: known,
  },
  additionalProperties: false,
  'x-unknown': 'warn',
})
