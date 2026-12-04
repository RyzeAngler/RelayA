import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { Loading, QueryError } from "../../components/ui";
import type { RoomDetail } from "../../types/studio";
import { MessageTimeline } from "./MessageTimeline";
import { NativeInteractions } from "./NativeInteractions";
import { RoomComposer } from "./RoomComposer";

export function SessionChat({ detail }: { detail: RoomDetail }) {
  const roomID = detail.room.id;
  const messages = useQuery(
    studioQueries.messages(roomID, detail.room.active_session_id),
  );
  const plans = useQuery(
    studioQueries.plans(roomID, detail.room.active_session_id),
  );
  return (
    <section className="chat-col" aria-label="会话对话">
      {plans.isError && (
        <QueryError error={plans.error} retry={() => void plans.refetch()} />
      )}
      {messages.isError ? (
        <QueryError
          error={messages.error}
          retry={() => void messages.refetch()}
        />
      ) : messages.isPending ? (
        <Loading />
      ) : (
        <MessageTimeline
          key={`timeline-${detail.room.active_session_id}`}
          messages={messages.data.messages ?? []}
          agents={detail.agents}
          room={detail.room}
          plans={plans.data?.plans ?? []}
        />
      )}
      <NativeInteractions room={roomID} agents={detail.agents} />
      <RoomComposer key={detail.room.active_session_id} {...detail} />
    </section>
  );
}
