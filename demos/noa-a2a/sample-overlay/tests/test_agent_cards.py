from noa_trip_planner.a2a.cards import create_agent_cards


def test_schedule_card_can_target_the_enforcement_bridge() -> None:
    cards = create_agent_cards(
        "acme", "noa-a2a", schedule_url="acme/noa-a2a/schedule-enforcement"
    )

    assert cards["schedule_agent"].supported_interfaces[0].url == (
        "acme/noa-a2a/schedule-enforcement"
    )


def test_non_schedule_cards_remain_direct_when_schedule_is_enforced() -> None:
    cards = create_agent_cards(
        "acme", "noa-a2a", schedule_url="acme/noa-a2a/schedule-enforcement"
    )

    assert cards["itinerary_agent"].supported_interfaces[0].url == "acme/noa-a2a/itinerary_agent"
    assert cards["concierge_agent"].supported_interfaces[0].url == "acme/noa-a2a/concierge_agent"


def test_agent_cards_advertise_slimrpc_as_the_primary_binding() -> None:
    cards = create_agent_cards("agntcy", "trip-planner")

    assert set(cards) == {
        "moderator",
        "schedule_agent",
        "itinerary_agent",
        "concierge_agent",
    }
    for agent_name, card in cards.items():
        interface = card.supported_interfaces[0]
        assert interface.protocol_binding == "slimrpc"
        assert interface.protocol_version == "1.0"
        assert interface.url == f"agntcy/trip-planner/{agent_name}"
