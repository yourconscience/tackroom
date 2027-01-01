// tackroom in bb: a full-page navigation panel in the sidebar.
import { definePluginApp, experimental_lazy } from "@get-bb/plugin-sdk/app";

const TackroomTab = experimental_lazy(() =>
  import("./tab.js").then((module) => ({ default: module.TackroomTab })),
);

export default definePluginApp((app) => {
  app.slots.navPanel({
    id: "tackroom",
    title: "Tackroom",
    icon: "tackroom/tackroom",
    path: "tackroom",
    component: TackroomTab,
  });
});
