// tackroom in bb: a fixed tab in every thread's side panel. The tab's code
// loads when the tab first renders.
import { definePluginApp, experimental_lazy } from "@get-bb/plugin-sdk/app";

const TackroomTab = experimental_lazy(() =>
  import("./tab.js").then((module) => ({ default: module.TackroomTab })),
);

export default definePluginApp((app) => {
  app.slots.experimental_tab({
    context: { kind: "thread" },
    availability: "fixed",
    id: "tackroom",
    title: "tackroom",
    icon: "tackroom/tackroom",
    layout: "padded",
    component: TackroomTab,
  });
});
