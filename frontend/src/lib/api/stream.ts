export interface ViewDemand {
  readonly lease: string;
  readonly revision: number;
  readonly page: string;
  readonly connsActive: boolean;
  readonly logsActive: boolean;
}

export interface StreamCursor {
  readonly lease: string;
  readonly revision: number;
  readonly epoch: number;
  readonly seq: number;
}

/** Available when System.Capabilities includes telemetry.stream.v2. */
export interface ConnectionStreamApi {
  setDemand(intent: ViewDemand): Promise<void>;
  open(lease: string, revision: number): Promise<unknown>;
  ack(cursor: StreamCursor): Promise<void>;
}
