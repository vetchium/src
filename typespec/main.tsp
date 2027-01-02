import "@typespec/http";
import "@typespec/openapi3";

import "./common/common.tsp";
import "./common/opening_tags.tsp";
import "./common/openings.tsp";
import "./common/moderation.tsp";
import "./admin/admin.tsp";
import "./hub/hub.tsp";
import "./orgs/orgs.tsp";
import "./directory/directory.tsp";
import "./federation/commands.tsp";
import "./federation/events.tsp";
import "./federation/hiring.tsp";
import "./federation/marketplace.tsp";
import "./federation/posts.tsp";
import "./federation/follows.tsp";
import "./federation/moderation.tsp";

using TypeSpec.Http;

@service(#{ title: "Vetchium API" })
namespace Vetchium;
