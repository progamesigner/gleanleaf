import { readFileSync, writeFileSync } from 'node:fs'

const mode = process.argv[2]
if (process.argv.length !== 3 || !['--write', '--check'].includes(mode)) {
  throw new Error('Usage: node types.mjs --write|--check < openapi.json')
}

const { schemas } = JSON.parse(readFileSync(0, 'utf8')).components
const target = new URL('./native.generated.ts', import.meta.url)

function fieldType(field) {
  let type
  if (field.type === 'integer' || field.type === 'number') type = 'number'
  else if (field.type === 'string' || field.type === 'boolean') type = field.type
  else throw new Error('Unsupported OpenAPI field: ' + JSON.stringify(field))
  if (field.enum) type = field.enum.map(value => JSON.stringify(value)).join(' | ')
  return field.nullable ? type + ' | null' : type
}

function declaration(name) {
  const { properties, required = [] } = schemas[name]
  const fields = Object.keys(properties).sort().map(key => {
    const optional = required.includes(key) ? '' : '?'
    return '  ' + JSON.stringify(key) + optional + ': ' + fieldType(properties[key])
  })
  return 'export interface ' + name + ' {\n' + fields.join('\n') + '\n}'
}

const source = '// Generated from Gleanleaf OpenAPI by types.mjs.\n' +
  ['Feed', 'Article'].map(declaration).join('\n\n') + '\n'

if (mode === '--write') {
  writeFileSync(target, source)
} else if (readFileSync(target, 'utf8') !== source) {
  throw new Error('OpenAPI types changed. Run types.mjs --write with the same input.')
}
