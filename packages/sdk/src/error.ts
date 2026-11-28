export class GotikError extends Error {
  constructor(
    public readonly code: string,
    message: string,
    public readonly status = 0,
  ) {
    super(message)
    this.name = "GotikError"
  }
}
