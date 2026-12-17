import frappe
from frappe import _


@frappe.whitelist()
def get_invoice_status(name):
    doc = frappe.get_doc("Sales Invoice", name)
    doc.check_permission("read")
    return doc.status


@frappe.whitelist()
def update_credit_limit(customer, credit_limit):
    """Set a customer's credit limit from the dashboard dialog."""
    if not customer:
        frappe.throw(_("Customer is required"))
    frappe.db.set_value("Customer", customer, "custom_credit_limit", frappe.utils.flt(credit_limit))
    return {"customer": customer, "credit_limit": credit_limit}
