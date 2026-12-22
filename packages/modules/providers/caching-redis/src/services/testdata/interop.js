// Node.js side of the caching-redis interop test: the upstream
// RedisCachingProvider (built @medusajs/caching-redis of the reference
// checkout) sets tagged entries with an identity hasher, clears tags,
// then prints the entries it reads.
//   node interop.js <reference dir> <redis url> { prefix, tag, entries: [{ key, ttl }], clear: [tag], get: [key] }
const path = require("path")
const [reference, redisUrl, raw] = process.argv.slice(2)
const Redis = require(path.join(reference, "node_modules/ioredis"))
const { RedisCachingProvider } = require(path.join(
  reference,
  "packages/modules/providers/caching-redis/dist/services/redis-cache"
))
const input = JSON.parse(raw)

async function main() {
  const redisClient = new Redis(redisUrl)
  const provider = new RedisCachingProvider({
    redisClient,
    prefix: input.prefix,
    hasher: (value) => value,
    logger: console,
  })
  for (const e of input.entries ?? []) {
    await provider.set({ key: e.key, data: { key: e.key }, ttl: e.ttl, tags: [input.tag] })
  }
  if (input.clear?.length) {
    await provider.clear({ tags: input.clear })
  }
  const read = {}
  for (const key of input.get ?? []) {
    read[key] = (await provider.get({ key })) ?? null
  }
  await new Promise((resolve) => setTimeout(resolve, 100))
  await redisClient.quit()
  process.stdout.write(JSON.stringify(read), () => process.exit(0))
}

main().catch((e) => {
  console.error(e)
  process.exit(1)
})
