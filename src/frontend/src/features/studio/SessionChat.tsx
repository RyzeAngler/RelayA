import { useQuery } from "@tanstack/react-query";
import { studioQueries } from "../../api/studioQueries";
import { Loading, QueryError } from "../../components/ui";
import type { RoomDetail } from "../../types/studio";
import { MessageTimeline } from "./MessageTimeline";
import { RoomComposer } from "./RoomComposer";

export function SessionChat({
  detail,
  diff,
}: {
  detail: RoomDetail;
  diff: () => void;
}) {
  const roomID = detail.room.id;
  const messages = useQuery(
    studioQueries.messages(roomID, detail.room.active_session_id),
  );
  const plans = useQuery(
    studioQueries.plans(roomID, detail.room.active_session_id),
  );
  return (
    <section className="v3-chat-view" aria-label="会话对话">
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
          messages={messages.data.messages ?? []}
          agents={detail.agents}
          room={detail.room}
          plans={plans.data?.plans ?? []}
          onDiff={diff}
        />
      )}
      <RoomComposer key={detail.room.active_session_id} {...detail} />
    </section>
  );
}
