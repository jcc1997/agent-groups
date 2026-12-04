export type BusHandler = (data: unknown) => void

export class Bus {
  private handlers = new Map<string, Set<BusHandler>>()

  subscribe(topic: string, handler: BusHandler): () => void {
    const set = this.handlers.get(topic) ?? new Set<BusHandler>()
    set.add(handler)
    this.handlers.set(topic, set)
    return () => set.delete(handler)
  }

  publish(topic: string, data: unknown): void {
    const set = this.handlers.get(topic)
    if (!set) return
    for (const handler of [...set]) {
      try {
        handler(data)
      } catch (error) {
        console.error('[bus] handler failed', error)
      }
    }
  }
}
