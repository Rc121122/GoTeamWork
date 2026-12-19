// Subscriptions to events the Go app emits (see internal/app/app.go).

import { useEffect, useRef } from "react";
import { EventsOn } from "../../wailsjs/runtime/runtime";
import type {
  ClipboardHint,
  ConnectionState,
  HostEvent,
  HostEventType,
  Notice,
  TransferState,
} from "./types";

interface EventMap {
  "gtw:event": HostEvent;
  "gtw:connection": ConnectionState;
  "gtw:transfer": TransferState;
  "gtw:host": null;
  "gtw:clipboard": ClipboardHint;
  "gtw:notice": Notice;
}

/** Calls handler for every event of the given name while mounted. */
export function useAppEvent<K extends keyof EventMap>(name: K, handler: (data: EventMap[K]) => void) {
  // Keep the latest handler without resubscribing on every render.
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => EventsOn(name, (data: EventMap[K]) => ref.current(data)), [name]);
}

/** Calls handler for host events of the listed types. */
export function useHostEvent<T = unknown>(types: HostEventType[], handler: (data: T, type: HostEventType) => void) {
  const key = types.join(",");
  const ref = useRef(handler);
  ref.current = handler;
  useEffect(() => {
    const wanted = new Set(key.split(","));
    return EventsOn("gtw:event", (ev: HostEvent) => {
      if (wanted.has(ev.type)) ref.current(ev.data as T, ev.type);
    });
  }, [key]);
}
